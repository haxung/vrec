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
	s3Service  *S3Service
	resultRepo *repository.TranscriptionResultRepository
	logger     *zap.Logger
}

func NewSubtitleService(s3Service *S3Service, resultRepo *repository.TranscriptionResultRepository, logger *zap.Logger) *SubtitleService {
	return &SubtitleService{
		s3Service:  s3Service,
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

	if result.SubtitleText != nil || result.SubtitleS3Key != "" {
		return result, nil
	}
	transcript := result.ResultText
	if transcript == "" && result.ResultS3Key != "" {
		data, err := s.s3Service.Download(ctx, result.ResultS3Key)
		if err != nil {
			return nil, fmt.Errorf("read transcription: %w", err)
		}
		transcript = string(data)
	}
	srtContent, err := s.generateSRTFromASR(transcript)
	if err != nil {
		return nil, err
	}

	subtitleS3Key := s.s3Service.GenerateKeyWithFilename("subtitle", "subtitle.srt")
	_, err = s.s3Service.Upload(ctx, subtitleS3Key, strings.NewReader(srtContent), int64(len(srtContent)), "application/x-subrip")
	if err != nil {
		s.logger.Warn("failed to upload subtitle to s3",
			zap.String("order_no", orderNo.String()),
			zap.Error(err),
		)
		subtitleS3Key = ""
	}

	err = s.resultRepo.UpdateSubtitle(ctx, orderNo, subtitleS3Key, srtContent)
	if err != nil {
		return nil, fmt.Errorf("update subtitle failed: %w", err)
	}

	result.SubtitleS3Key = subtitleS3Key
	result.SubtitleText = &srtContent

	s.logger.Info("subtitle generated",
		zap.String("order_no", orderNo.String()),
		zap.String("subtitle_s3_key", subtitleS3Key),
	)

	return result, nil
}

func (s *SubtitleService) GetSubtitleContent(ctx context.Context, orderNo uuid.UUID) (string, error) {
	result, err := s.resultRepo.GetByOrderNo(ctx, orderNo)
	if err != nil {
		return "", err
	}
	if result == nil || (result.SubtitleText == nil && result.SubtitleS3Key == "") {
		return "", errors.ErrSubtitleNotFound
	}
	if result.SubtitleText != nil {
		return *result.SubtitleText, nil
	}
	data, err := s.s3Service.Download(ctx, result.SubtitleS3Key)
	return string(data), err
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
