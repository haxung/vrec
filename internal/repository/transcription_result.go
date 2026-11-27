package repository

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"vrec/internal/model"
)

type TranscriptionResultRepository struct {
	db                   *sql.DB
	compressionThreshold int
}

func NewTranscriptionResultRepository(db *sql.DB, compressionThresholdBytes ...int) *TranscriptionResultRepository {
	return &TranscriptionResultRepository{db: db, compressionThreshold: resultCompressionThreshold(compressionThresholdBytes)}
}

func (r *TranscriptionResultRepository) Create(ctx context.Context, result *model.TranscriptionResult) error {
	body, err := encodeResultBody(result.ResultText, r.compressionThreshold)
	if err != nil {
		return err
	}
	query := `
		INSERT INTO transcription_results (order_no, result_s3_key, result_text, subtitle_s3_key)
		VALUES (?, ?, ?, ?)
		RETURNING id, created_at`
	return r.db.QueryRowContext(ctx, query, result.OrderNo, result.ResultS3Key, body, result.SubtitleS3Key).
		Scan(&result.ID, &result.CreatedAt)
}

func (r *TranscriptionResultRepository) GetByOrderNo(ctx context.Context, orderNo uuid.UUID) (*model.TranscriptionResult, error) {
	query := `
		SELECT id, order_no, COALESCE(result_s3_key, ''), COALESCE(result_text, ''),
		       COALESCE(subtitle_s3_key, ''), subtitle_text, created_at
		FROM transcription_results WHERE order_no = ?`
	result := &model.TranscriptionResult{}
	var body, subtitle []byte
	err := r.db.QueryRowContext(ctx, query, orderNo).
		Scan(&result.ID, &result.OrderNo, &result.ResultS3Key, &body, &result.SubtitleS3Key, &subtitle, &result.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	result.ResultText, err = decodeResultBody(body)
	if err != nil {
		return nil, err
	}
	if subtitle != nil {
		text, err := decodeResultBody(subtitle)
		if err != nil {
			return nil, err
		}
		result.SubtitleText = &text
	}
	return result, nil
}

func (r *TranscriptionResultRepository) UpdateSubtitle(ctx context.Context, orderNo uuid.UUID, subtitleS3Key, content string) error {
	body, err := encodeResultBody(content, r.compressionThreshold)
	if err != nil {
		return err
	}
	query := `UPDATE transcription_results SET subtitle_s3_key = ?, subtitle_text = ? WHERE order_no = ?`
	_, err = r.db.ExecContext(ctx, query, subtitleS3Key, body, orderNo)
	return err
}
