package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/pkg/errors"
)

type OrderService struct {
	orderRepo *repository.OrderRepository

	asrService *ASRService
	logger     *zap.Logger
}

func NewOrderService(orderRepo *repository.OrderRepository, asrService *ASRService, logger *zap.Logger) *OrderService {
	return &OrderService{
		orderRepo: orderRepo,

		asrService: asrService,
		logger:     logger,
	}
}

func (s *OrderService) CreateOrder(ctx context.Context, ownerID int64, originalURL string, source model.OrderSource, audioInfo *AudioInfo, needSubtitle, needMeetingNote bool, callbackURL string, upload *UploadResult) (*model.Order, error) {
	orderNo, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate order UUID: %w", err)
	}
	order := newOrder(orderNo, ownerID, originalURL, source, audioInfo, needSubtitle, needMeetingNote, callbackURL, upload)
	if err := s.orderRepo.Create(ctx, order); err != nil {
		return nil, err
	}
	return order, nil
}

func newOrder(orderNo uuid.UUID, ownerID int64, originalURL string, source model.OrderSource, audioInfo *AudioInfo, needSubtitle, needMeetingNote bool, callbackURL string, upload *UploadResult) *model.Order {
	return &model.Order{
		OwnerID:         &ownerID,
		OrderNo:         orderNo,
		Status:          model.OrderStatusPending,
		S3Key:           upload.Key,
		S3URL:           upload.URL,
		S3ExpiresAt:     &upload.ExpiresAt,
		OriginalURL:     originalURL,
		Source:          source,
		CallbackURL:     callbackURL,
		AudioDuration:   audioInfo.Duration,
		AudioFormat:     audioInfo.Format,
		SampleRate:      audioInfo.SampleRate,
		Channels:        audioInfo.Channels,
		BitRate:         audioInfo.BitRate,
		Codec:           audioInfo.Codec,
		NeedSubtitle:    needSubtitle,
		NeedMeetingNote: needMeetingNote,
	}

}

func (s *OrderService) DeleteRecord(ctx context.Context, ownerID int64, orderNo uuid.UUID) (bool, error) {
	return s.orderRepo.DeleteRecord(ctx, ownerID, orderNo)
}

func (s *OrderService) GetByOrderNo(ctx context.Context, orderNo uuid.UUID) (*model.Order, error) {
	order, err := s.orderRepo.GetByOrderNo(ctx, orderNo)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, errors.ErrOrderNotFound
	}
	return order, nil
}

func (s *OrderService) GetUserOrders(ctx context.Context, ownerID int64, limit int, afterOrderNo string, afterCreatedAt time.Time) ([]*model.Order, error) {
	return s.orderRepo.GetAll(ctx, &ownerID, limit, afterOrderNo, afterCreatedAt)
}

func (s *OrderService) GetUserOrderPage(ctx context.Context, ownerID int64, page, limit int, search string) (*repository.OrderPage, error) {
	return s.orderRepo.GetPage(ctx, ownerID, page, limit, search)
}

func (s *OrderService) UpdateStatus(ctx context.Context, orderNo uuid.UUID, status model.OrderStatus) error {
	return s.orderRepo.UpdateStatus(ctx, orderNo, status)
}

func (s *OrderService) MarkProcessing(ctx context.Context, orderNo uuid.UUID, taskID string) (bool, error) {
	return s.orderRepo.MarkProcessing(ctx, orderNo, taskID)
}

func (s *OrderService) IsS3URLExpired(order *model.Order) bool {
	if order.S3URL == "" || order.S3ExpiresAt == nil {
		return true
	}
	return time.Now().After(*order.S3ExpiresAt)
}

func (s *OrderService) CancelOrder(ctx context.Context, orderNo uuid.UUID, taskID string) error {
	canceled, err := s.orderRepo.CancelOrder(ctx, orderNo)
	if err != nil || !canceled {
		return err
	}
	if taskID != "" {
		if err := s.asrService.CancelTask(ctx, taskID); err != nil {
			s.logger.Warn("failed to cancel asr task",
				zap.String("task_id", taskID),
				zap.String("order_no", orderNo.String()),
				zap.Error(err),
			)
		}
	}

	return nil
}

func (s *OrderService) GetRecoverableOrders(ctx context.Context) ([]*model.Order, error) {
	return s.orderRepo.GetRecoverableOrders(ctx)
}

func (s *OrderService) CompleteOrder(ctx context.Context, orderNo uuid.UUID, resultS3Key, resultText string) (bool, error) {
	return s.orderRepo.CompleteOrder(ctx, orderNo, resultS3Key, resultText)
}
