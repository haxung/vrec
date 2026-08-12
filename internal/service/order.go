package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"vrec/internal/config"
	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/pkg/errors"
)

type OrderService struct {
	cfg        *config.Config
	orderRepo  *repository.OrderRepository
	resultRepo *repository.TranscriptionResultRepository
	s3Service  *S3Service
	asrService *ASRService
	logger     *zap.Logger
}

func NewOrderService(cfg *config.Config, orderRepo *repository.OrderRepository, resultRepo *repository.TranscriptionResultRepository, s3Service *S3Service, asrService *ASRService, logger *zap.Logger) *OrderService {
	return &OrderService{
		cfg:        cfg,
		orderRepo:  orderRepo,
		resultRepo: resultRepo,
		s3Service:  s3Service,
		asrService: asrService,
		logger:     logger,
	}
}

func (s *OrderService) CreateOrder(ctx context.Context, originalURL string, source model.OrderSource, audioInfo *AudioInfo, sizeBytes int64, needSubtitle, needMeetingNote bool, callbackURL string) (*model.Order, error) {
	order := &model.Order{
		OrderNo:        uuid.New(),
		Status:         model.OrderStatusPending,
		OriginalURL:    originalURL,
		Source:         source,
		CallbackURL:    callbackURL,
		AudioDuration:  audioInfo.Duration,
		AudioFormat:    audioInfo.Format,
		SampleRate:     audioInfo.SampleRate,
		Channels:       audioInfo.Channels,
		BitRate:        audioInfo.BitRate,
		Codec:          audioInfo.Codec,
		NeedSubtitle:   needSubtitle,
		NeedMeetingNote: needMeetingNote,
	}

	if err := s.orderRepo.Create(ctx, order); err != nil {
		return nil, err
	}

	return order, nil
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

func (s *OrderService) GetUserOrders(ctx context.Context, limit int, afterOrderNo string, afterCreatedAt time.Time) ([]*model.Order, error) {
	return s.orderRepo.GetAll(ctx, limit, afterOrderNo, afterCreatedAt)
}

func (s *OrderService) UpdateStatus(ctx context.Context, orderNo uuid.UUID, status model.OrderStatus) error {
	return s.orderRepo.UpdateStatus(ctx, orderNo, status)
}

func (s *OrderService) UpdateTaskID(ctx context.Context, orderNo uuid.UUID, taskID string) error {
	return s.orderRepo.UpdateTaskID(ctx, orderNo, taskID)
}

func (s *OrderService) UpdateS3Info(ctx context.Context, orderNo uuid.UUID, s3URL, s3Key string, expiresAt *time.Time) error {
	return s.orderRepo.UpdateS3Info(ctx, orderNo, s3URL, s3Key, expiresAt)
}

func (s *OrderService) IsS3URLExpired(order *model.Order) bool {
	if order.S3URL == "" || order.S3ExpiresAt == nil {
		return true
	}
	return time.Now().After(*order.S3ExpiresAt)
}

func (s *OrderService) CancelOrder(ctx context.Context, orderNo uuid.UUID, taskID string) error {
	// 先调用 ASR 取消任务
	if taskID != "" {
		if err := s.asrService.CancelTask(ctx, taskID); err != nil {
			s.logger.Warn("failed to cancel asr task",
				zap.String("task_id", taskID),
				zap.String("order_no", orderNo.String()),
				zap.Error(err),
			)
		}
	}

	return s.orderRepo.CancelOrder(ctx, orderNo)
}

func (s *OrderService) GetProcessingOrders(ctx context.Context) ([]*model.Order, error) {
	return s.orderRepo.GetProcessingOrders(ctx)
}

func (s *OrderService) CreateTranscriptionResult(ctx context.Context, orderNo uuid.UUID, resultS3Key, resultText string) error {
	result := &model.TranscriptionResult{
		OrderNo:     orderNo,
		ResultS3Key: resultS3Key,
		ResultText:  resultText,
	}
	return s.resultRepo.Create(ctx, result)
}
