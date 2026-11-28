package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/pkg/errors"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type SubtitleService struct {
	resultRepo *repository.TranscriptionResultRepository
	logger     *zap.Logger
}

func NewSubtitleService(resultRepo *repository.TranscriptionResultRepository, logger *zap.Logger) *SubtitleService {
	return &SubtitleService{
		resultRepo: resultRepo,
		logger:     logger,
	}
}

func (s *SubtitleService) GenerateSubtitle(ctx context.Context, orderNo uuid.UUID) (*model.TranscriptionResult, error) {
	result, err := s.resultRepo.GetByOrderNo(ctx, orderNo)
	if err != nil {
		return nil, fmt.Errorf("get transcription result failed: %w", err)
	}
	if result == nil {
		return nil, fmt.Errorf("transcription result not found")
	}

	if result.SubtitleText != nil {
		return result, nil
	}
	transcript := result.ResultText
	srtContent, err := s.generateSRTFromASR(transcript)
	if err != nil {
		return nil, err
	}

	if err := s.resultRepo.UpdateSubtitle(ctx, orderNo, srtContent); err != nil {
		return nil, fmt.Errorf("update subtitle failed: %w", err)
	}

	result.SubtitleText = &srtContent

	s.logger.Info("subtitle generated",
		zap.String("order_no", orderNo.String()),
	)

	return result, nil
}

func (s *SubtitleService) GetSubtitleContent(ctx context.Context, orderNo uuid.UUID) (string, error) {
	result, err := s.resultRepo.GetByOrderNo(ctx, orderNo)
	if err != nil {
		return "", err
	}
	if result == nil || result.SubtitleText == nil {
		return "", errors.ErrSubtitleNotFound
	}
	return *result.SubtitleText, nil
}

func formatSRTTime(d time.Duration) string {
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60
	seconds := int(d.Seconds()) % 60
	millis := int(d.Milliseconds()) % 1000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", hours, minutes, seconds, millis)
}

func (s *SubtitleService) generateSRTFromASR(asrJSON string) (string, error) {
	if asrJSON == "" {
		return "", nil
	}

	var transcription model.TranscriptionResponse
	if err := json.Unmarshal([]byte(asrJSON), &transcription); err != nil {
		return "", err
	}

	var srt strings.Builder
	index := 1

	for _, transcript := range transcription.Transcripts {
		for _, sentence := range transcript.Sentences {
			if sentence.Text == "" {
				continue
			}

			startTime := time.Duration(sentence.BeginTime) * time.Millisecond
			endTime := time.Duration(sentence.EndTime) * time.Millisecond

			fmt.Fprintf(&srt, "%d\n", index)
			fmt.Fprintf(&srt, "%s --> %s\n", formatSRTTime(startTime), formatSRTTime(endTime))
			srt.WriteString(sentence.Text)
			srt.WriteString("\n\n")
			index++
		}
	}

	return srt.String(), nil
}
