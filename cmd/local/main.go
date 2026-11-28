package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"vrec/internal/config"
	"vrec/internal/service"
	"vrec/pkg/logger"
)

func main() {
	startupLog := logger.NewStartupLogger()
	configPath := flag.String("config", "config.toml", "config file path")
	workerNum := flag.Int("workers", 2, "number of concurrent workers")
	path := flag.String("path", "", "audio file or directory path (relative or absolute)")
	flag.Parse()
	if *workerNum < 1 {
		startupLog.Fatal("workers must be at least 1")
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		startupLog.Fatal("failed to load config", zap.Error(err))
	}

	zapLog, err := logger.NewLogger(&cfg.Logger)
	if err != nil {
		startupLog.Fatal("failed to create logger", zap.Error(err))
	}
	defer zapLog.Sync()

	s3Service := service.NewS3Service(cfg, zapLog)
	asrService := service.NewASRService(&cfg.ASR, zapLog)
	llmService := service.NewLLMService(&cfg.LLM, zapLog)
	audioService := service.NewAudioService(zapLog)

	processPath := *path
	if processPath == "" {
		processPath = cfg.Input.Path
	}
	if processPath == "" {
		processPath = "./audio"
	}

	outputDir := cfg.Input.OutputDir
	if outputDir == "" {
		outputDir = "./output"
	}
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		zapLog.Fatal("failed to create output dir", zap.String("path", outputDir), zap.Error(err))
	}

	state := loadState(outputDir)

	audioFiles, err := findAudioFiles(processPath, outputDir, llmService.IsEnabled(), zapLog)
	if err != nil {
		zapLog.Fatal("failed to find audio files", zap.Error(err))
	}

	if len(audioFiles) == 0 {
		zapLog.Info("no audio files to process")
		return
	}

	zapLog.Info("found audio files",
		zap.Int("count", len(audioFiles)),
		zap.Int("workers", *workerNum))

	tasks := make(chan fileTask, len(audioFiles))
	for _, f := range audioFiles {
		absPath, err := filepath.Abs(f.audioPath)
		if err != nil {
			zapLog.Fatal("failed to resolve audio path", zap.Error(err))
		}
		if state[absPath] == nil {
			state[absPath] = &fileState{AudioPath: absPath}
		}
		f.state = state[absPath]
		tasks <- f
	}
	close(tasks)

	var wg sync.WaitGroup
	var failures atomic.Int64
	for i := 0; i < *workerNum; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			failures.Add(processWorker(workerID, s3Service, asrService, llmService, audioService, outputDir, tasks, zapLog))
		}(i)
	}

	wg.Wait()

	saveState(outputDir, state)
	if count := failures.Load(); count > 0 {
		zapLog.Fatal("audio processing failed", zap.Int64("failed_files", count))
	}
	zapLog.Info("all tasks completed")
}

type fileTask struct {
	audioPath   string
	summaryOnly bool
	state       *fileState
}

// state.txt 每行依次保存音频绝对路径、S3 key 和任务 ID，以制表符分隔。
const stateSeparator = "\t"

func loadState(outputDir string) map[string]*fileState {
	statePath := filepath.Join(outputDir, "state.txt")
	f, err := os.Open(statePath)
	if err != nil {
		return make(map[string]*fileState)
	}
	defer f.Close()

	state := make(map[string]*fileState)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		fs := parseStateLine(line)
		if fs != nil {
			state[fs.AudioPath] = fs
		}
	}
	return state
}

func saveState(outputDir string, state map[string]*fileState) {
	statePath := filepath.Join(outputDir, "state.txt")
	f, err := os.Create(statePath)
	if err != nil {
		return
	}
	defer f.Close()

	for _, fs := range state {
		fmt.Fprintln(f, fs.toLine())
	}
}

type fileState struct {
	AudioPath string
	S3Key     string
	TaskID    string
}

func (fs *fileState) toLine() string {
	return strings.Join([]string{
		fs.AudioPath,
		fs.S3Key,
		fs.TaskID,
	}, stateSeparator)
}

func parseStateLine(line string) *fileState {
	parts := strings.Split(line, stateSeparator)
	if len(parts) < 3 {
		return nil
	}
	fs := &fileState{
		AudioPath: parts[0],
		S3Key:     parts[1],
		TaskID:    parts[2],
	}
	return fs
}

func findAudioFiles(path, outputDir string, needSummary bool, zapLog *zap.Logger) ([]fileTask, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	supportedExtensions := map[string]bool{
		".mp3":  true,
		".wav":  true,
		".m4a":  true,
		".ogg":  true,
		".flac": true,
		".aac":  true,
		".wma":  true,
	}

	var files []fileTask
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				ext := strings.ToLower(filepath.Ext(entry.Name()))
				if supportedExtensions[ext] {
					files = append(files, fileTask{audioPath: filepath.Join(path, entry.Name())})
				}
			}
		}
	} else {
		ext := strings.ToLower(filepath.Ext(path))
		if supportedExtensions[ext] {
			files = append(files, fileTask{audioPath: path})
		}
	}

	var unprocessed []fileTask
	for _, f := range files {
		basename := getBasename(f.audioPath)
		transcriptPath := filepath.Join(outputDir, basename+".txt")
		if fileExists(transcriptPath) {
			if needSummary && !fileExists(filepath.Join(outputDir, basename+"_summary.txt")) {
				f.summaryOnly = true
				unprocessed = append(unprocessed, f)
				continue
			}
			zapLog.Info("output exists, skipping",
				zap.String("path", f.audioPath),
				zap.String("output", transcriptPath))
			continue
		}
		unprocessed = append(unprocessed, f)
	}

	return unprocessed, nil
}

func getBasename(path string) string {
	filename := filepath.Base(path)
	return filename[:len(filename)-len(filepath.Ext(filename))]
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func processWorker(
	workerID int,
	s3Service *service.S3Service,
	asrService *service.ASRService,
	llmService *service.LLMService,
	audioService *service.AudioService,
	outputDir string,
	tasks <-chan fileTask,
	zapLog *zap.Logger,
) int64 {
	var failures int64
	for task := range tasks {
		zapLog.Info("processing audio",
			zap.Int("worker_id", workerID),
			zap.String("path", task.audioPath))
		if err := processAudioFile(context.Background(), s3Service, asrService, llmService, audioService, task, outputDir, zapLog); err != nil {
			failures++
			zapLog.Error("failed to process audio",
				zap.Int("worker_id", workerID),
				zap.String("path", task.audioPath),
				zap.Error(err))
		} else {
			zapLog.Info("completed audio",
				zap.Int("worker_id", workerID),
				zap.String("path", task.audioPath))
		}
	}
	return failures
}

func processAudioFile(
	ctx context.Context,
	s3Service *service.S3Service,
	asrService *service.ASRService,
	llmService *service.LLMService,
	audioService *service.AudioService,
	task fileTask,
	outputDir string,
	zapLog *zap.Logger,
) error {
	basename := getBasename(task.audioPath)
	if task.summaryOnly {
		transcript, err := os.ReadFile(filepath.Join(outputDir, basename+".txt"))
		if err != nil {
			return fmt.Errorf("read saved transcript: %w", err)
		}
		return generateMeetingSummary(ctx, llmService, string(transcript), filepath.Join(outputDir, basename+"_summary.txt"), zapLog)
	}

	fs := task.state

	var s3URL string
	var s3Key string

	if fs.S3Key != "" {
		newURL, err := s3Service.GeneratePresignedURLByS3Key(ctx, fs.S3Key)
		if err == nil && newURL != "" {
			s3URL = newURL
			s3Key = fs.S3Key
			zapLog.Info("s3 key reused, regenerated presigned url",
				zap.String("basename", basename),
				zap.String("s3_key", s3Key))
		} else {
			zapLog.Info("s3 key invalid, will re-upload",
				zap.String("basename", basename),
				zap.String("s3_key", fs.S3Key),
				zap.Error(err))
		}
	}

	if s3URL == "" {
		audioInfo, err := audioService.ProbeFile(ctx, task.audioPath)
		if err != nil {
			return fmt.Errorf("probe audio file failed: %w", err)
		}
		zapLog.Info("audio info",
			zap.String("basename", basename),
			zap.Int64("duration", audioInfo.Duration),
			zap.String("format", audioInfo.Format),
			zap.Int64("size", audioInfo.Size))

		s3Key = s3Service.GenerateKeyWithFilename("audio", task.audioPath)
		audioFile, err := os.Open(task.audioPath)
		if err != nil {
			return fmt.Errorf("open audio file failed: %w", err)
		}

		contentType := mime.TypeByExtension(filepath.Ext(task.audioPath))
		uploadResult, err := s3Service.Upload(ctx, s3Key, audioFile, audioInfo.Size, contentType)
		audioFile.Close()
		if err != nil {
			return fmt.Errorf("upload to s3 failed: %w", err)
		}
		s3URL = uploadResult.URL
		zapLog.Info("uploaded to s3",
			zap.String("basename", basename),
			zap.String("url", s3URL))

		fs.S3Key = s3Key
	}

	var resultURL string

	if taskID := fs.TaskID; taskID != "" {
		zapLog.Info("checking existing asr order",
			zap.String("basename", basename),
			zap.String("task_id", taskID))

		status, url, err := asrService.GetStatus(ctx, taskID)
		if err != nil {
			zapLog.Warn("asr order query failed, creating new order",
				zap.String("task_id", taskID),
				zap.Error(err))
		} else {
			switch status {
			case service.TaskStatusSUCCEEDED:
				resultURL = url
				zapLog.Info("asr order succeeded",
					zap.String("basename", basename),
					zap.String("result_url", resultURL))
			case service.TaskStatusFAILED, service.TaskStatusCANCELED:
				zapLog.Info("asr order failed/canceled, creating new order",
					zap.String("task_id", taskID),
					zap.String("status", status))
			default:
				zapLog.Info("asr order pending, polling",
					zap.String("basename", basename),
					zap.String("task_id", taskID),
					zap.String("status", status))
				url, err := pollASRStatus(ctx, asrService, taskID, zapLog)
				if err != nil {
					return fmt.Errorf("poll asr status failed: %w", err)
				}
				resultURL = url
			}
		}
	}

	if resultURL == "" {
		asrResp, err := asrService.Transcribe(ctx, &service.TranscribeRequest{
			AudioURL: s3URL,
		})
		if err != nil {
			return fmt.Errorf("submit asr task failed: %w", err)
		}
		fs.TaskID = asrResp.TaskID
		zapLog.Info("asr task submitted",
			zap.String("basename", basename),
			zap.String("task_id", asrResp.TaskID))

		resultURL, err = pollASRStatus(ctx, asrService, asrResp.TaskID, zapLog)
		if err != nil {
			return fmt.Errorf("poll asr status failed: %w", err)
		}
	}

	return saveTranscriptionResult(ctx, llmService, resultURL, outputDir, basename, zapLog)
}

func saveTranscriptionResult(ctx context.Context, llmService *service.LLMService, resultURL, outputDir, basename string, zapLog *zap.Logger) error {
	transcriptText, err := downloadText(ctx, resultURL)
	if err != nil {
		return fmt.Errorf("download transcription failed: %w", err)
	}

	rawPath := filepath.Join(outputDir, basename+"_raw.txt")
	if err := os.WriteFile(rawPath, []byte(transcriptText), 0644); err != nil {
		return fmt.Errorf("save raw transcript failed: %w", err)
	}
	zapLog.Info("raw transcript saved",
		zap.String("basename", basename),
		zap.String("path", rawPath))

	dialogueText, err := service.FormatTranscriptionDialogue(transcriptText)
	if err != nil {
		zapLog.Warn("parse transcription failed, using raw text",
			zap.String("basename", basename),
			zap.Error(err))
		dialogueText = transcriptText
	}

	transcriptPath := filepath.Join(outputDir, basename+".txt")
	if err := os.WriteFile(transcriptPath, []byte(dialogueText), 0644); err != nil {
		return fmt.Errorf("save transcript failed: %w", err)
	}
	zapLog.Info("transcript saved",
		zap.String("basename", basename),
		zap.String("path", transcriptPath))

	if llmService != nil && llmService.IsEnabled() {
		summaryPath := filepath.Join(outputDir, basename+"_summary.txt")
		if !fileExists(summaryPath) {
			return generateMeetingSummary(ctx, llmService, dialogueText, summaryPath, zapLog)
		}
	}

	return nil
}

func pollASRStatus(ctx context.Context, asrService *service.ASRService, taskID string, zapLog *zap.Logger) (string, error) {
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(30 * time.Second):
		}

		status, resultURL, err := asrService.GetStatus(ctx, taskID)
		if err != nil {
			return "", err
		}

		switch status {
		case service.TaskStatusSUCCEEDED:
			return resultURL, nil
		case service.TaskStatusFAILED, service.TaskStatusCANCELED:
			return "", fmt.Errorf("asr task %s", status)
		}

		zapLog.Info("asr task status", zap.String("task_id", taskID), zap.String("status", status))
	}
}

func generateMeetingSummary(ctx context.Context, llmService *service.LLMService, text, outputPath string, zapLog *zap.Logger) error {
	summaryText, err := llmService.GenerateMeetingSummary(ctx, &service.GenerateSummaryRequest{
		Text: text,
	})
	if err != nil {
		return fmt.Errorf("generate meeting summary failed: %w", err)
	}

	if err := os.WriteFile(outputPath, []byte(summaryText), 0644); err != nil {
		return fmt.Errorf("save summary failed: %w", err)
	}
	zapLog.Info("summary saved",
		zap.String("path", outputPath))

	return nil
}

func downloadText(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	return string(body), nil
}
