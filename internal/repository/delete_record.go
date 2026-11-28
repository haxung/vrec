package repository

import (
	"context"

	"github.com/google/uuid"
)

func (r *OrderRepository) DeleteRecord(ctx context.Context, ownerID int64, orderNo uuid.UUID) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx, `
		UPDATE orders SET deleted_at = CURRENT_TIMESTAMP
		WHERE order_no = ? AND owner_id = ? AND deleted_at IS NULL
			AND status IN ('success', 'failed', 'canceled', 'expired')`, orderNo, ownerID)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM direct_uploads WHERE id = ?", orderNo); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
