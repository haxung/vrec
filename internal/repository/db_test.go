package repository

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"vrec/internal/config"
	"vrec/internal/model"
)

func TestSQLiteOrdersAndResults(t *testing.T) {
	ctx := context.Background()
	cfg := &config.DBConfig{Path: filepath.Join(t.TempDir(), "vrec data.db")}
	db, err := NewDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	orders := NewOrderRepository(db)
	for range 3 {
		order := &model.Order{OrderNo: uuid.New(), Status: model.OrderStatusPending}
		if err := orders.Create(ctx, order); err != nil {
			t.Fatal(err)
		}
		if order.ID == 0 || order.CreatedAt.IsZero() {
			t.Fatalf("missing generated fields: %+v", order)
		}
	}

	first, err := orders.GetAll(ctx, nil, 1, "", time.Time{})
	if err != nil || len(first) != 1 {
		t.Fatalf("get first page: %v, %v", first, err)
	}
	order := first[0]
	next, err := orders.GetAll(ctx, nil, 3, order.OrderNo.String(), order.CreatedAt)
	if err != nil || len(next) != 2 || next[0].OrderNo == order.OrderNo || next[1].OrderNo == order.OrderNo {
		t.Fatalf("invalid second page: %v, %v", next, err)
	}
	if changed, err := orders.MarkProcessing(ctx, order.OrderNo, "asr-task"); err != nil || !changed {
		t.Fatal(err)
	}

	transcripts := NewTranscriptionResultRepository(db)
	if err := transcripts.Create(ctx, &model.TranscriptionResult{OrderNo: order.OrderNo, ResultText: "transcript"}); err != nil {
		t.Fatal(err)
	}
	summaries := NewMeetingSummaryRepository(db)
	if err := summaries.Create(ctx, &model.MeetingSummary{OrderNo: order.OrderNo, SummaryText: "summary"}); err != nil {
		t.Fatal(err)
	}
	if err := transcripts.Create(ctx, &model.TranscriptionResult{OrderNo: uuid.New()}); err == nil {
		t.Fatal("saved transcription without an order")
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = NewDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	pending, err := NewOrderRepository(db).GetRecoverableOrders(ctx)
	if err != nil || len(pending) != 1 || pending[0].TaskID != "asr-task" {
		t.Fatalf("processing tasks after reopen: %v, %v", pending, err)
	}
	saved, err := NewTranscriptionResultRepository(db).GetByOrderNo(ctx, order.OrderNo)
	if err != nil || saved == nil || saved.ResultText != "transcript" {
		t.Fatalf("transcription after reopen: %v, %v", saved, err)
	}
	summary, err := NewMeetingSummaryRepository(db).GetByOrderNo(ctx, order.OrderNo)
	if err != nil || summary == nil || summary.SummaryText != "summary" {
		t.Fatalf("summary after reopen: %v, %v", summary, err)
	}
}

func TestRecoverableOrdersAndAtomicCompletion(t *testing.T) {
	cfg := &config.DBConfig{Path: filepath.Join(t.TempDir(), "orders.db")}
	db, err := NewDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()

	ctx := t.Context()
	repo := NewOrderRepository(db)
	queued := &model.Order{OrderNo: uuid.New(), Status: model.OrderStatusPending, S3Key: "audio/queued.wav"}
	running := &model.Order{OrderNo: uuid.New(), Status: model.OrderStatusProcessing, TaskID: "running-task"}
	canceled := &model.Order{OrderNo: uuid.New(), Status: model.OrderStatusProcessing, TaskID: "canceled-task"}
	for _, order := range []*model.Order{queued, running, canceled} {
		if err := repo.Create(ctx, order); err != nil {
			t.Fatal(err)
		}
	}
	if changed, err := repo.CancelOrder(ctx, canceled.OrderNo); err != nil || !changed {
		t.Fatalf("cancel: changed=%v err=%v", changed, err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = NewDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	repo = NewOrderRepository(db)
	available, err := repo.GetRecoverableOrders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(available) != 2 {
		t.Fatalf("expected queued and running orders after reopen, got %d", len(available))
	}
	if changed, err := repo.CompleteOrder(ctx, canceled.OrderNo, "ignored"); err != nil || changed {
		t.Fatalf("complete canceled order: changed=%v err=%v", changed, err)
	}
	if changed, err := repo.CompleteOrder(ctx, running.OrderNo, "result"); err != nil || !changed {
		t.Fatalf("complete running order: changed=%v err=%v", changed, err)
	}
	if changed, err := repo.CompleteOrder(ctx, running.OrderNo, "duplicate"); err != nil || changed {
		t.Fatalf("complete twice: changed=%v err=%v", changed, err)
	}
	result, err := NewTranscriptionResultRepository(db).GetByOrderNo(ctx, running.OrderNo)
	if err != nil || result == nil || result.ResultText != "result" {
		t.Fatalf("original result not preserved: %v %v", result, err)
	}
	order, err := repo.GetByOrderNo(ctx, running.OrderNo)
	if err != nil || order == nil || order.Status != model.OrderStatusSuccess {
		t.Fatalf("order not completed: %v %v", order, err)
	}
}

func TestDropResultObjectKeysPreservesBodies(t *testing.T) {
	ctx := t.Context()
	db, err := NewDB(&config.DBConfig{Path: filepath.Join(t.TempDir(), "results.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for _, statement := range []string{
		"ALTER TABLE transcription_results ADD COLUMN result_s3_key TEXT",
		"ALTER TABLE transcription_results ADD COLUMN subtitle_s3_key TEXT",
		"ALTER TABLE meeting_summaries ADD COLUMN summary_s3_key TEXT",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	order := &model.Order{OrderNo: uuid.New(), Status: model.OrderStatusPending, S3Key: "audio/example.wav"}
	if err := NewOrderRepository(db).Create(ctx, order); err != nil {
		t.Fatal(err)
	}
	results := NewTranscriptionResultRepository(db, 1)
	summaries := NewMeetingSummaryRepository(db, 1)
	if err := results.Create(ctx, &model.TranscriptionResult{OrderNo: order.OrderNo, ResultText: "sample transcript"}); err != nil {
		t.Fatal(err)
	}
	if err := results.UpdateSubtitle(ctx, order.OrderNo, "sample subtitle"); err != nil {
		t.Fatal(err)
	}
	if err := summaries.Create(ctx, &model.MeetingSummary{OrderNo: order.OrderNo, SummaryText: "sample summary"}); err != nil {
		t.Fatal(err)
	}
	if err := initializeSchema(db); err != nil {
		t.Fatal(err)
	}
	var columns int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM pragma_table_info('transcription_results') WHERE name IN ('result_s3_key', 'subtitle_s3_key')) +
		(SELECT count(*) FROM pragma_table_info('meeting_summaries') WHERE name = 'summary_s3_key')`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("legacy columns still present: %d, %v", columns, err)
	}
	result, err := results.GetByOrderNo(ctx, order.OrderNo)
	if err != nil || result == nil || result.ResultText != "sample transcript" || result.SubtitleText == nil || *result.SubtitleText != "sample subtitle" {
		t.Fatalf("transcription or subtitle lost: %v", err)
	}
	summary, err := summaries.GetByOrderNo(ctx, order.OrderNo)
	if err != nil || summary == nil || summary.SummaryText != "sample summary" {
		t.Fatalf("summary lost: %v", err)
	}
	stored, err := NewOrderRepository(db).GetByOrderNo(ctx, order.OrderNo)
	if err != nil || stored == nil || stored.S3Key != order.S3Key {
		t.Fatalf("audio reference lost: %v", err)
	}
}
