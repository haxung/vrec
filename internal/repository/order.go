package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
	"vrec/internal/model"
)

type OrderRepository struct {
	db                   *sql.DB
	compressionThreshold int
}

func NewOrderRepository(db *sql.DB, compressionThresholdBytes ...int) *OrderRepository {
	return &OrderRepository{db: db, compressionThreshold: resultCompressionThreshold(compressionThresholdBytes)}
}

func (r *OrderRepository) Create(ctx context.Context, order *model.Order) error {
	return r.create(ctx, order, false)
}

func (r *OrderRepository) CreateFromDirectUpload(ctx context.Context, order *model.Order) error {
	return r.create(ctx, order, true)
}

func (r *OrderRepository) create(ctx context.Context, order *model.Order, directUpload bool) error {
	query := `
		INSERT INTO orders (
			owner_id, order_no, status, task_id, callback_url,
			original_url, source,
			audio_duration, audio_format, sample_rate, channels, bit_rate, codec,
			s3_key, s3_url, s3_expires_at,
			need_subtitle, need_meeting_note
		) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		WHERE NOT ? OR EXISTS (SELECT 1 FROM direct_uploads WHERE id = ? AND owner_id = ? AND expires_at > ?)
		RETURNING id, created_at, updated_at`
	return r.db.QueryRowContext(ctx, query,
		order.OwnerID, order.OrderNo, order.Status, order.TaskID, order.CallbackURL,
		order.OriginalURL, order.Source,
		order.AudioDuration, order.AudioFormat, order.SampleRate, order.Channels, order.BitRate, order.Codec,
		order.S3Key, order.S3URL, order.S3ExpiresAt,
		order.NeedSubtitle, order.NeedMeetingNote,
		directUpload, order.OrderNo, order.OwnerID, time.Now().UTC(),
	).Scan(&order.ID, &order.CreatedAt, &order.UpdatedAt)
}

func (r *OrderRepository) HasOrderAudio(ctx context.Context, orderNo uuid.UUID, key string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM orders WHERE order_no = ? AND s3_key = ?)", orderNo, key).Scan(&exists)
	return exists, err
}

func (r *OrderRepository) GetByOrderNo(ctx context.Context, orderNo uuid.UUID) (*model.Order, error) {
	query := `
		SELECT id, order_no, status, task_id, callback_url,
			original_url, source,
			audio_duration, audio_format, sample_rate, channels, bit_rate, codec,
			s3_key, s3_url, s3_expires_at,
			need_subtitle, need_meeting_note,
			created_at, updated_at
		FROM orders WHERE order_no = ? AND deleted_at IS NULL`
	order := &model.Order{}
	err := r.db.QueryRowContext(ctx, query, orderNo).
		Scan(
			&order.ID, &order.OrderNo, &order.Status, &order.TaskID, &order.CallbackURL,
			&order.OriginalURL, &order.Source,
			&order.AudioDuration, &order.AudioFormat, &order.SampleRate, &order.Channels, &order.BitRate, &order.Codec,
			&order.S3Key, &order.S3URL, &order.S3ExpiresAt,
			&order.NeedSubtitle, &order.NeedMeetingNote,
			&order.CreatedAt, &order.UpdatedAt,
		)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return order, err
}

func (r *OrderRepository) GetAll(ctx context.Context, ownerID *int64, limit int, afterOrderNo string, afterCreatedAt time.Time) ([]*model.Order, error) {
	var query string
	var rows *sql.Rows
	var err error

	if afterOrderNo != "" {
		query = `
			SELECT id, order_no, status, task_id, callback_url,
				original_url, source,
				audio_duration, audio_format, sample_rate, channels, bit_rate, codec,
				s3_key, s3_url, s3_expires_at,
				need_subtitle, need_meeting_note,
				created_at, updated_at
			FROM orders WHERE deleted_at IS NULL AND owner_id IS ? AND (created_at, order_no) < (?, ?)
			ORDER BY created_at DESC, order_no DESC
			LIMIT ?`
		rows, err = r.db.QueryContext(ctx, query, ownerID, afterCreatedAt.UTC().Format("2006-01-02 15:04:05.000"), afterOrderNo, limit)
	} else {
		query = `
			SELECT id, order_no, status, task_id, callback_url,
				original_url, source,
				audio_duration, audio_format, sample_rate, channels, bit_rate, codec,
				s3_key, s3_url, s3_expires_at,
				need_subtitle, need_meeting_note,
				created_at, updated_at
			FROM orders WHERE deleted_at IS NULL AND owner_id IS ?
			ORDER BY created_at DESC, order_no DESC
			LIMIT ?`
		rows, err = r.db.QueryContext(ctx, query, ownerID, limit)
	}
	if err != nil {
		return nil, err
	}
	return scanOrders(rows)
}

func scanOrders(rows *sql.Rows) ([]*model.Order, error) {
	defer rows.Close()

	var orders []*model.Order
	for rows.Next() {
		order := &model.Order{}
		if err := rows.Scan(
			&order.ID, &order.OrderNo, &order.Status, &order.TaskID,
			&order.CallbackURL,
			&order.OriginalURL, &order.Source,
			&order.AudioDuration, &order.AudioFormat, &order.SampleRate, &order.Channels, &order.BitRate, &order.Codec,
			&order.S3Key, &order.S3URL, &order.S3ExpiresAt,
			&order.NeedSubtitle, &order.NeedMeetingNote,
			&order.CreatedAt, &order.UpdatedAt,
		); err != nil {
			return nil, err
		}
		orders = append(orders, order)
	}
	return orders, rows.Err()
}

func (r *OrderRepository) UpdateStatus(ctx context.Context, orderNo uuid.UUID, status model.OrderStatus) error {
	_, err := r.db.ExecContext(ctx, "UPDATE orders SET status = ? WHERE order_no = ? AND deleted_at IS NULL AND status IN ('pending', 'processing')", status, orderNo)
	return err
}

func (r *OrderRepository) MarkProcessing(ctx context.Context, orderNo uuid.UUID, taskID string) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE orders SET task_id = ?, status = 'processing'
		WHERE order_no = ? AND deleted_at IS NULL AND status IN ('pending', 'processing') AND COALESCE(task_id, '') = ''`, taskID, orderNo)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count != 0, err
}

func (r *OrderRepository) CompleteOrder(ctx context.Context, orderNo uuid.UUID, s3Key, text string) (bool, error) {
	body, err := encodeResultBody(text, r.compressionThreshold)
	if err != nil {
		return false, err
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx, "UPDATE orders SET status = 'success' WHERE order_no = ? AND deleted_at IS NULL AND status = 'processing'", orderNo)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return false, err
	}
	// Older versions could save a result before committing the order status.
	result, err = tx.ExecContext(ctx, "UPDATE transcription_results SET result_s3_key = ?, result_text = ? WHERE order_no = ?", s3Key, body, orderNo)
	if err != nil {
		return false, err
	}
	count, err = result.RowsAffected()
	if err != nil {
		return false, err
	}
	if count == 0 {
		if _, err := tx.ExecContext(ctx, "INSERT INTO transcription_results(order_no, result_s3_key, result_text, subtitle_s3_key) VALUES (?, ?, ?, '')", orderNo, s3Key, body); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (r *OrderRepository) GetRecoverableOrders(ctx context.Context) ([]*model.Order, error) {
	query := `
		SELECT id, order_no, status, task_id, callback_url,
			original_url, source,
			audio_duration, audio_format, sample_rate, channels, bit_rate, codec,
			s3_key, s3_url, s3_expires_at,
			need_subtitle, need_meeting_note,
			created_at, updated_at
		FROM orders
		WHERE deleted_at IS NULL AND status IN ('pending', 'processing')
			AND (COALESCE(task_id, '') <> '' OR COALESCE(s3_key, '') <> '')
		ORDER BY created_at ASC`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return scanOrders(rows)
}

func (r *OrderRepository) CancelOrder(ctx context.Context, orderNo uuid.UUID) (bool, error) {
	result, err := r.db.ExecContext(ctx, "UPDATE orders SET status = 'canceled' WHERE order_no = ? AND deleted_at IS NULL AND status IN ('pending', 'processing')", orderNo)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count != 0, err
}

func (r *OrderRepository) IsOwnedBy(ctx context.Context, orderNo string, ownerID int64) (bool, error) {
	var owned bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM orders WHERE order_no = ? AND owner_id = ? AND deleted_at IS NULL)", orderNo, ownerID).Scan(&owned)
	return owned, err
}
