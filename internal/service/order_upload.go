package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"vrec/internal/model"
)

var ErrOrderAudioUpload = errors.New("order audio upload failed")

type OrderUpload struct {
	OwnerID         int64
	Filename        string
	OriginalURL     string
	Source          model.OrderSource
	Audio           *AudioInfo
	NeedSubtitle    bool
	NeedMeetingNote bool
	CallbackURL     string
}

func (s *OrderService) UploadAndCreateOrder(ctx context.Context, storage *S3Service, body io.Reader, input OrderUpload) (*model.Order, error) {
	orderNo, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate order UUID: %w", err)
	}

	key := storage.GenerateKeyWithFilename("audio", input.Filename)
	upload, err := storage.Upload(ctx, key, body, input.Audio.Size, "")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOrderAudioUpload, err)
	}
	originalURL := input.OriginalURL
	if input.Source == model.OrderSourceStream {
		originalURL = upload.URL
	}
	order := newOrder(orderNo, input.OwnerID, originalURL, input.Source, input.Audio,
		input.NeedSubtitle, input.NeedMeetingNote, input.CallbackURL, upload)
	if err := s.orderRepo.Create(ctx, order); err != nil {
		s.cleanupUnclaimedAudio(ctx, storage, orderNo, key)
		return nil, fmt.Errorf("save uploaded order: %w", err)
	}
	return order, nil
}

func (s *OrderService) cleanupUnclaimedAudio(ctx context.Context, storage *S3Service, orderNo uuid.UUID, key string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	claimed, err := s.orderRepo.HasOrderAudio(cleanup, orderNo, key)
	if err != nil {
		s.logger.Warn("could not verify uploaded audio ownership", zap.String("order_no", orderNo.String()), zap.Error(err))
		return
	}
	if !claimed {
		if err := storage.deleteObject(cleanup, key); err != nil {
			s.logger.Warn("could not remove unclaimed audio", zap.String("order_no", orderNo.String()))
		}
	}
}
