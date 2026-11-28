package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

type DirectUpload struct {
	ID        uuid.UUID
	OwnerID   int64
	Filename  string
	SizeBytes int64
	ExpiresAt time.Time
}

func (r *OrderRepository) SaveDirectUpload(ctx context.Context, upload DirectUpload) error {
	if _, err := r.db.ExecContext(ctx, "DELETE FROM direct_uploads WHERE expires_at <= ?", time.Now().UTC()); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO direct_uploads (id, owner_id, filename, size_bytes, expires_at)
		VALUES (?, ?, ?, ?, ?)`, upload.ID, upload.OwnerID, upload.Filename, upload.SizeBytes, upload.ExpiresAt)
	return err
}

func (r *OrderRepository) FindDirectUpload(ctx context.Context, id uuid.UUID, ownerID int64) (*DirectUpload, error) {
	upload := &DirectUpload{ID: id, OwnerID: ownerID}
	err := r.db.QueryRowContext(ctx, `SELECT filename, size_bytes, expires_at
		FROM direct_uploads WHERE id = ? AND owner_id = ?`, id, ownerID).
		Scan(&upload.Filename, &upload.SizeBytes, &upload.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return upload, err
}
