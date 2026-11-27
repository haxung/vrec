package repository

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"vrec/internal/model"
)

type MeetingSummaryRepository struct {
	db                   *sql.DB
	compressionThreshold int
}

func NewMeetingSummaryRepository(db *sql.DB, compressionThresholdBytes ...int) *MeetingSummaryRepository {
	return &MeetingSummaryRepository{db: db, compressionThreshold: resultCompressionThreshold(compressionThresholdBytes)}
}

func (r *MeetingSummaryRepository) Create(ctx context.Context, summary *model.MeetingSummary) error {
	body, err := encodeResultBody(summary.SummaryText, r.compressionThreshold)
	if err != nil {
		return err
	}
	query := `
		INSERT INTO meeting_summaries (order_no, summary_s3_key, summary_text)
		VALUES (?, ?, ?)
		RETURNING id, created_at`
	return r.db.QueryRowContext(ctx, query, summary.OrderNo, summary.SummaryS3Key, body).
		Scan(&summary.ID, &summary.CreatedAt)
}

func (r *MeetingSummaryRepository) GetByOrderNo(ctx context.Context, orderNo uuid.UUID) (*model.MeetingSummary, error) {
	query := `
		SELECT id, order_no, COALESCE(summary_s3_key, ''), COALESCE(summary_text, ''), created_at
		FROM meeting_summaries WHERE order_no = ?`
	summary := &model.MeetingSummary{}
	var body []byte
	err := r.db.QueryRowContext(ctx, query, orderNo).
		Scan(&summary.ID, &summary.OrderNo, &summary.SummaryS3Key, &body, &summary.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	summary.SummaryText, err = decodeResultBody(body)
	if err != nil {
		return nil, err
	}
	return summary, nil
}
