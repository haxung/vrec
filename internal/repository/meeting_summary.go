package repository

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"vrec/internal/model"
)

type MeetingSummaryRepository struct {
	db *sql.DB
}

func NewMeetingSummaryRepository(db *sql.DB) *MeetingSummaryRepository {
	return &MeetingSummaryRepository{db: db}
}

func (r *MeetingSummaryRepository) Create(ctx context.Context, summary *model.MeetingSummary) error {
	query := `
		INSERT INTO meeting_summaries (order_no, summary_s3_key, summary_text)
		VALUES (?, ?, ?)
		RETURNING id, created_at`
	return r.db.QueryRowContext(ctx, query, summary.OrderNo, summary.SummaryS3Key, summary.SummaryText).
		Scan(&summary.ID, &summary.CreatedAt)
}

func (r *MeetingSummaryRepository) GetByOrderNo(ctx context.Context, orderNo uuid.UUID) (*model.MeetingSummary, error) {
	query := `
		SELECT id, order_no, summary_s3_key, summary_text, created_at
		FROM meeting_summaries WHERE order_no = ?`
	summary := &model.MeetingSummary{}
	err := r.db.QueryRowContext(ctx, query, orderNo).
		Scan(&summary.ID, &summary.OrderNo, &summary.SummaryS3Key, &summary.SummaryText, &summary.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return summary, err
}
