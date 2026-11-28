package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

type ArtifactKind string

const (
	ArtifactSubtitles    ArtifactKind = "subtitles"
	ArtifactMeetingNotes ArtifactKind = "meeting_notes"
)

type ArtifactStatus string

const (
	ArtifactQueued     ArtifactStatus = "queued"
	ArtifactProcessing ArtifactStatus = "processing"
	ArtifactSuccess    ArtifactStatus = "success"
	ArtifactFailed     ArtifactStatus = "failed"
)

type ArtifactJob struct {
	OrderNo uuid.UUID
	Lease   int64
}

func (r *OrderRepository) EnqueueArtifact(ctx context.Context, orderNo uuid.UUID, kind ArtifactKind) (ArtifactStatus, error) {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO artifact_jobs(order_no, kind, status, queued_at)
		SELECT order_no, ?, 'queued', ? FROM orders
		WHERE order_no = ? AND deleted_at IS NULL AND status = 'success'
		ON CONFLICT(order_no, kind) DO UPDATE SET status = 'queued', queued_at = excluded.queued_at, lease_until = 0
		WHERE artifact_jobs.status = 'failed'`, kind, time.Now().UnixMilli(), orderNo)
	if err != nil {
		return "", err
	}
	return r.ArtifactStatus(ctx, orderNo, kind)
}

func (r *OrderRepository) ArtifactStatus(ctx context.Context, orderNo uuid.UUID, kind ArtifactKind) (ArtifactStatus, error) {
	var status ArtifactStatus
	err := r.db.QueryRowContext(ctx, `SELECT status FROM artifact_jobs WHERE order_no = ? AND kind = ?`, orderNo, kind).Scan(&status)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return status, err
}

func (r *OrderRepository) ClaimArtifact(ctx context.Context, kind ArtifactKind, now time.Time, lease time.Duration) (*ArtifactJob, error) {
	job := &ArtifactJob{}
	err := r.db.QueryRowContext(ctx, `
		UPDATE artifact_jobs SET status = 'processing', lease_until = ?
		WHERE kind = ? AND order_no = (
			SELECT jobs.order_no FROM artifact_jobs jobs JOIN orders USING (order_no)
			WHERE jobs.kind = ? AND orders.deleted_at IS NULL
				AND (jobs.status = 'queued' OR (jobs.status = 'processing' AND jobs.lease_until <= ?))
			ORDER BY jobs.queued_at, jobs.order_no LIMIT 1
		)
		RETURNING order_no, lease_until`, now.Add(lease).UnixMilli(), kind, kind, now.UnixMilli()).Scan(&job.OrderNo, &job.Lease)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return job, err
}

func (r *OrderRepository) FinishArtifact(ctx context.Context, kind ArtifactKind, job *ArtifactJob, status ArtifactStatus) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE artifact_jobs SET status = ?, lease_until = 0
		WHERE order_no = ? AND kind = ? AND status = 'processing' AND lease_until = ?`,
		status, job.OrderNo, kind, job.Lease)
	return err
}
