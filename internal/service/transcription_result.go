package service

import (
	"context"

	"github.com/google/uuid"
	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/pkg/errors"
)

type TranscriptionResultService struct {
	resultRepo *repository.TranscriptionResultRepository
}

func NewTranscriptionResultService(resultRepo *repository.TranscriptionResultRepository) *TranscriptionResultService {
	return &TranscriptionResultService{resultRepo: resultRepo}
}

func (s *TranscriptionResultService) GetByOrderNo(ctx context.Context, orderNo uuid.UUID) (*model.TranscriptionResult, error) {
	result, err := s.resultRepo.GetByOrderNo(ctx, orderNo)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.ErrResultNotFound
	}
	return result, nil
}
