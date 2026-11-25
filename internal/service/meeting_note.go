package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/pkg/errors"
)

type MeetingNoteService struct {
	llmService  *LLMService
	s3Service   *S3Service
	summaryRepo *repository.MeetingSummaryRepository
	resultRepo  *repository.TranscriptionResultRepository
	logger      *zap.Logger
}

func NewMeetingNoteService(llmService *LLMService, s3Service *S3Service, summaryRepo *repository.MeetingSummaryRepository, resultRepo *repository.TranscriptionResultRepository, logger *zap.Logger) *MeetingNoteService {
	return &MeetingNoteService{
		llmService:  llmService,
		s3Service:   s3Service,
		summaryRepo: summaryRepo,
		resultRepo:  resultRepo,
		logger:      logger,
	}
}

func formatTime(ms int64) string {
	totalSec := ms / 1000
	hours := totalSec / 3600
	minutes := (totalSec % 3600) / 60
	seconds := totalSec % 60
	return fmt.Sprintf("%02d:%02d:%02d", hours, minutes, seconds)
}

// FormatTranscriptionDialogue 解析 ASR JSON 结果并格式化为对话格式
func FormatTranscriptionDialogue(asrJSON string) (string, error) {
	var resp model.TranscriptionResponse
	if err := json.Unmarshal([]byte(asrJSON), &resp); err != nil {
		return asrJSON, err
	}

	var lines []string
	for _, transcript := range resp.Transcripts {
		for _, sentence := range transcript.Sentences {
			text := sentence.Text
			if sentence.SpeakerID != nil {
				text = fmt.Sprintf("说话人%d: %s", *sentence.SpeakerID, text)
			}
			line := fmt.Sprintf("[%s] %s", formatTime(sentence.BeginTime), text)
			lines = append(lines, line)
		}
	}

	if len(lines) == 0 {
		for _, transcript := range resp.Transcripts {
			if transcript.Text != "" {
				lines = append(lines, transcript.Text)
			}
		}
	}

	return strings.Join(lines, "\n"), nil
}

func (s *MeetingNoteService) GenerateMeetingNote(ctx context.Context, orderNo uuid.UUID) (*model.MeetingSummary, error) {
	if !s.llmService.IsEnabled() {
		return nil, fmt.Errorf("llm is not enabled, please enable it in config")
	}

	existing, err := s.summaryRepo.GetByOrderNo(ctx, orderNo)
	if err != nil || existing != nil {
		return existing, err
	}

	result, err := s.resultRepo.GetByOrderNo(ctx, orderNo)
	if err != nil {
		return nil, fmt.Errorf("get transcription result failed: %w", err)
	}
	if result == nil {
		return nil, fmt.Errorf("transcription result not found")
	}

	transcript := result.ResultText
	if transcript == "" && result.ResultS3Key != "" {
		data, err := s.s3Service.Download(ctx, result.ResultS3Key)
		if err != nil {
			return nil, fmt.Errorf("read transcription: %w", err)
		}
		transcript = string(data)
	}
	dialogueText, err := FormatTranscriptionDialogue(transcript)
	if err != nil {
		s.logger.Warn("failed to parse ASR result as structured format, using raw text",
			zap.String("order_no", orderNo.String()),
			zap.Error(err))
		dialogueText = transcript
	}

	summaryText, err := s.llmService.GenerateMeetingSummary(ctx, &GenerateSummaryRequest{
		Text: dialogueText,
	})
	if err != nil {
		return nil, fmt.Errorf("generate meeting summary failed: %w", err)
	}

	summaryS3Key := s.s3Service.GenerateKeyWithFilename("meeting_summary", "meeting_summary.md")
	_, err = s.s3Service.Upload(ctx, summaryS3Key, strings.NewReader(summaryText), int64(len(summaryText)), "text/markdown")
	if err != nil {
		s.logger.Warn("failed to upload meeting summary to s3",
			zap.String("order_no", orderNo.String()),
			zap.Error(err),
		)
		summaryS3Key = ""
	}

	summary := &model.MeetingSummary{
		OrderNo:      orderNo,
		SummaryS3Key: summaryS3Key,
		SummaryText:  summaryText,
	}

	if err := s.summaryRepo.Create(ctx, summary); err != nil {
		return nil, fmt.Errorf("save meeting summary failed: %w", err)
	}

	s.logger.Info("meeting note generated",
		zap.String("order_no", orderNo.String()),
	)

	return summary, nil
}

func (s *MeetingNoteService) GetMeetingNoteContent(ctx context.Context, orderNo uuid.UUID) (string, error) {
	summary, err := s.summaryRepo.GetByOrderNo(ctx, orderNo)
	if err != nil {
		return "", err
	}
	if summary == nil {
		return "", errors.ErrMeetingNoteNotFound
	}
	if summary.SummaryText != "" {
		return summary.SummaryText, nil
	}
	if summary.SummaryS3Key == "" {
		return "", nil
	}
	data, err := s.s3Service.Download(ctx, summary.SummaryS3Key)
	return string(data), err
}

func (s *MeetingNoteService) IsLLMEnabled() bool {
	return s.llmService.IsEnabled()
}
