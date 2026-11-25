package repository

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"vrec/internal/model"
)

var generatedOrderSuffix = regexp.MustCompile(`(?i)-[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}(\.[^.]+)?$`)

func orderName(originalURL, orderNo string) string {
	parsed, err := url.Parse(originalURL)
	if err != nil || parsed.Host == "" {
		return orderNo
	}
	path := parsed.EscapedPath()
	name, err := url.PathUnescape(path[strings.LastIndexByte(path, '/')+1:])
	if err != nil || name == "" {
		return orderNo
	}
	return strings.ToLower(generatedOrderSuffix.ReplaceAllString(name, "$1"))
}

type OrderPage struct {
	Orders     []*model.Order `json:"orders"`
	Page       int            `json:"page"`
	TotalPages int            `json:"total_pages"`
	Total      int            `json:"total"`
}

func (r *OrderRepository) GetPage(ctx context.Context, ownerID int64, page, limit int, search string) (*OrderPage, error) {
	where := " WHERE owner_id = ? AND deleted_at IS NULL"
	args := []any{ownerID}
	if search != "" {
		where += " AND (instr(lower(order_no), ?) > 0 OR instr(vrec_order_name(COALESCE(original_url, ''), order_no), ?) > 0)"
		term := strings.ToLower(search)
		args = append(args, term, term)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	result := &OrderPage{}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM orders"+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = max(1, (result.Total+limit-1)/limit)
	result.Page = min(page, result.TotalPages)
	rows, err := tx.QueryContext(ctx, `
		SELECT id, order_no, status, task_id, callback_url,
			original_url, source,
			audio_duration, audio_format, sample_rate, channels, bit_rate, codec,
			s3_key, s3_url, s3_expires_at,
			need_subtitle, need_meeting_note,
			created_at, updated_at
		FROM orders`+where+`
		ORDER BY created_at DESC, order_no DESC
		LIMIT ? OFFSET ?`, append(args, limit, (result.Page-1)*limit)...)
	if err != nil {
		return nil, err
	}
	result.Orders, err = scanOrders(rows)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}
