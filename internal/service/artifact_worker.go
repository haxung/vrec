package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"vrec/internal/repository"
)

type ArtifactGenerator func(context.Context, uuid.UUID) error

func (s *OrderService) RunArtifactWorker(ctx context.Context, kind repository.ArtifactKind, generate ArtifactGenerator) {
	const (
		timeout = 3 * time.Minute
		lease   = timeout + 30*time.Second
	)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		job, err := s.orderRepo.ClaimArtifact(ctx, kind, time.Now(), lease)
		if err != nil && ctx.Err() == nil {
			s.logger.Error("claim artifact job", zap.String("kind", string(kind)), zap.Error(err))
		}
		if err != nil || job == nil {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				continue
			}
		}

		work, cancel := context.WithTimeout(ctx, timeout)
		err = generate(work, job.OrderNo)
		cancel()

		status := repository.ArtifactSuccess
		log := s.logger.With(zap.String("kind", string(kind)), zap.String("order_no", job.OrderNo.String()))
		if err != nil {
			if ctx.Err() != nil {
				status = repository.ArtifactQueued
			} else {
				status = repository.ArtifactFailed
				log.Warn("generate artifact", zap.Error(err))
			}
		}
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		if err := s.orderRepo.FinishArtifact(save, kind, job, status); err != nil {
			log.Error("save artifact status", zap.Error(err))
		}
		cancel()
	}
}

func (s *OrderService) EnqueueArtifact(ctx context.Context, orderNo uuid.UUID, kind repository.ArtifactKind) (repository.ArtifactStatus, error) {
	return s.orderRepo.EnqueueArtifact(ctx, orderNo, kind)
}

func (s *OrderService) ArtifactStatus(ctx context.Context, orderNo uuid.UUID, kind repository.ArtifactKind) (repository.ArtifactStatus, error) {
	return s.orderRepo.ArtifactStatus(ctx, orderNo, kind)
}
