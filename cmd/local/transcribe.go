package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.uber.org/zap"

	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/internal/service"
)

const summarySuffix = "_summary.txt"

type batchTranscriber struct {
	storage   *service.S3Service
	asr       *service.ASRService
	llm       *service.LLMService
	audio     *service.AudioService
	outputDir string
	store     *repository.BatchStore
	log       *zap.Logger
}

func (b batchTranscriber) runTask(ctx context.Context, task fileTask) error {
	state := task.state
	err := ctx.Err()
	if err == nil {
		state.Status = model.OrderStatusProcessing
		state.Failure = ""
		if saveErr := b.store.Save(ctx, *state); saveErr != nil {
			err = fmt.Errorf("save processing status: %w", saveErr)
		} else {
			err = b.transcribe(ctx, task)
		}
	}

	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	switch {
	case err == nil:
		state.Status = model.OrderStatusSuccess
	case errors.Is(context.Cause(ctx), errBatchCanceled):
		state.Status = model.OrderStatusCanceled
		if state.TaskID != "" && !task.summaryOnly && b.asr != nil {
			cancelCtx, stop := context.WithTimeout(saveCtx, 5*time.Second)
			cancelErr := b.asr.CancelTask(cancelCtx, state.TaskID)
			stop()
			if cancelErr == nil {
				state.TaskID = ""
			} else {
				state.Failure = "本地已取消，未确认远端取消"
				b.log.Warn("could not confirm ASR cancellation", zap.String("task_id", state.TaskID))
			}
		}
	case ctx.Err() != nil:
		state.Status = model.OrderStatusPending
	default:
		state.Status = model.OrderStatusFailed
		state.Failure = "处理失败，详情见本地日志"
	}
	if saveErr := b.store.Save(saveCtx, *state); saveErr != nil {
		return errors.Join(err, fmt.Errorf("save final status: %w", saveErr))
	}
	return err
}

func (b batchTranscriber) transcribe(ctx context.Context, task fileTask) error {
	basename := getBasename(task.audioPath)
	if task.summaryOnly {
		transcript, err := os.ReadFile(filepath.Join(b.outputDir, basename+".txt"))
		if err != nil {
			return fmt.Errorf("read saved transcript: %w", err)
		}
		return generateMeetingSummary(ctx, b.llm, string(transcript), filepath.Join(b.outputDir, basename+summarySuffix), b.log)
	}

	resultURL, err := b.transcriptionURL(ctx, task)
	if err != nil {
		return err
	}
	return saveTranscriptionResult(ctx, b.llm, resultURL, b.outputDir, basename, b.log)
}

func (b batchTranscriber) transcriptionURL(ctx context.Context, task fileTask) (string, error) {
	state := task.state
	if state.TaskID != "" {
		status, resultURL, err := b.asr.GetStatus(ctx, state.TaskID)
		if err != nil {
			return "", fmt.Errorf("query saved ASR task: %w", err)
		}
		switch status {
		case service.TaskStatusSUCCEEDED:
			return resultURL, nil
		case service.TaskStatusFAILED, service.TaskStatusCANCELED:
			b.log.Info("resubmitting ended ASR task", zap.String("task_id", state.TaskID), zap.String("status", status))
		default:
			return pollASRStatus(ctx, b.asr, state.TaskID, b.log)
		}
	}

	audioURL, err := b.audioURL(ctx, task)
	if err != nil {
		return "", err
	}
	result, err := b.asr.Transcribe(ctx, &service.TranscribeRequest{AudioURL: audioURL})
	if err != nil {
		return "", fmt.Errorf("submit ASR task: %w", err)
	}
	state.TaskID = result.TaskID
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := b.store.Save(saveCtx, *state); err != nil {
		return "", fmt.Errorf("save submitted ASR task: %w", err)
	}
	return pollASRStatus(ctx, b.asr, state.TaskID, b.log)
}

func (b batchTranscriber) audioURL(ctx context.Context, task fileTask) (string, error) {
	state := task.state
	if state.S3Key != "" {
		if address, err := b.storage.GeneratePresignedURLByS3Key(ctx, state.S3Key); err == nil && address != "" {
			return address, nil
		}
	}
	info, err := b.audio.ProbeFile(ctx, task.audioPath)
	if err != nil {
		return "", fmt.Errorf("probe audio: %w", err)
	}
	file, err := os.Open(task.audioPath)
	if err != nil {
		return "", fmt.Errorf("open audio: %w", err)
	}
	defer file.Close()

	key := b.storage.GenerateKeyWithFilename("audio", task.audioPath)
	uploaded, err := b.storage.Upload(ctx, key, file, info.Size, "")
	if err != nil {
		return "", fmt.Errorf("upload audio: %w", err)
	}
	state.S3Key = uploaded.Key
	if err := b.store.Save(ctx, *state); err != nil {
		return "", fmt.Errorf("save uploaded audio: %w", err)
	}
	return uploaded.URL, nil
}

func saveTranscriptionResult(ctx context.Context, llmService *service.LLMService, resultURL, outputDir, basename string, zapLog *zap.Logger) error {
	transcriptText, err := service.DownloadTranscription(ctx, resultURL)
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
		summaryPath := filepath.Join(outputDir, basename+summarySuffix)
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
