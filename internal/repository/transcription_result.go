package repository

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"vrec/internal/model"
)

type TranscriptionResultRepository struct {
	db *sql.DB
}

func NewTranscriptionResultRepository(db *sql.DB) *TranscriptionResultRepository {
	return &TranscriptionResultRepository{db: db}
}

func (r *TranscriptionResultRepository) Create(ctx context.Context, result *model.TranscriptionResult) error {
	query := `
		INSERT INTO transcription_results (order_no, result_s3_key, result_text, subtitle_s3_key)
		VALUES (?, ?, ?, ?)
		RETURNING id, created_at`
	return r.db.QueryRowContext(ctx, query, result.OrderNo, result.ResultS3Key, result.ResultText, result.SubtitleS3Key).
		Scan(&result.ID, &result.CreatedAt)
}

func (r *TranscriptionResultRepository) GetByOrderNo(ctx context.Context, orderNo uuid.UUID) (*model.TranscriptionResult, error) {
	query := `
		SELECT id, order_no, result_s3_key, result_text, subtitle_s3_key, subtitle_text, created_at
		FROM transcription_results WHERE order_no = ?`
	result := &model.TranscriptionResult{}
	err := r.db.QueryRowContext(ctx, query, orderNo).
		Scan(&result.ID, &result.OrderNo, &result.ResultS3Key, &result.ResultText, &result.SubtitleS3Key, &result.SubtitleText, &result.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return result, err
}

func (r *TranscriptionResultRepository) UpdateSubtitle(ctx context.Context, orderNo uuid.UUID, subtitleS3Key, content string) error {
	query := `UPDATE transcription_results SET subtitle_s3_key = ?, subtitle_text = ? WHERE order_no = ?`
	_, err := r.db.ExecContext(ctx, query, subtitleS3Key, content, orderNo)
	return err
}
