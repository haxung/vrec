package repository

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"vrec/internal/config"
	"vrec/internal/model"
)

func TestResultCompressionStorage(t *testing.T) {
	ctx := t.Context()
	db, err := NewDB(&config.DBConfig{Path: filepath.Join(t.TempDir(), "results.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const threshold = 32
	orders := NewOrderRepository(db, threshold)
	results := NewTranscriptionResultRepository(db, threshold)
	summaries := NewMeetingSummaryRepository(db, threshold)
	body := strings.Repeat("会议记录", 50)

	for _, existing := range []bool{false, true} {
		order := &model.Order{OrderNo: uuid.New(), Status: model.OrderStatusPending}
		if err := orders.Create(ctx, order); err != nil {
			t.Fatal(err)
		}
		if existing {
			if err := results.Create(ctx, &model.TranscriptionResult{OrderNo: order.OrderNo, ResultText: body}); err != nil {
				t.Fatal(err)
			}
			var storageType string
			if err := db.QueryRow("SELECT typeof(result_text) FROM transcription_results WHERE order_no = ?", order.OrderNo).Scan(&storageType); err != nil || storageType != "blob" {
				t.Fatalf("created transcription storage = %q, err = %v", storageType, err)
			}
		}
		if changed, err := orders.MarkProcessing(ctx, order.OrderNo, "test-task"); err != nil || !changed {
			t.Fatalf("mark processing: changed=%v err=%v", changed, err)
		}
		if changed, err := orders.CompleteOrder(ctx, order.OrderNo, "", body); err != nil || !changed {
			t.Fatalf("complete order: changed=%v err=%v", changed, err)
		}
		result, err := results.GetByOrderNo(ctx, order.OrderNo)
		if err != nil || result == nil || result.ResultText != body || result.SubtitleText != nil {
			t.Fatalf("completed transcription or NULL subtitle failed to round trip: %v", err)
		}

		subtitle := strings.Repeat("s", threshold)
		if err := results.UpdateSubtitle(ctx, order.OrderNo, "", subtitle); err != nil {
			t.Fatal(err)
		}
		var resultType, subtitleType, prefix string
		if err := db.QueryRow(`SELECT typeof(result_text), typeof(subtitle_text), hex(substr(result_text, 1, 3))
			FROM transcription_results WHERE order_no = ?`, order.OrderNo).Scan(&resultType, &subtitleType, &prefix); err != nil {
			t.Fatal(err)
		}
		if resultType != "blob" || prefix != "1F8B08" || subtitleType != "text" {
			t.Fatalf("stored types = %q, %q, prefix = %q", resultType, subtitleType, prefix)
		}
		result, err = results.GetByOrderNo(ctx, order.OrderNo)
		if err != nil || result == nil || result.ResultText != body || result.SubtitleText == nil || *result.SubtitleText != subtitle {
			t.Fatalf("mixed TEXT and BLOB failed to round trip: %v", err)
		}
		if err := results.UpdateSubtitle(ctx, order.OrderNo, "", ""); err != nil {
			t.Fatal(err)
		}
		result, err = results.GetByOrderNo(ctx, order.OrderNo)
		if err != nil || result == nil || result.SubtitleText == nil || *result.SubtitleText != "" {
			t.Fatalf("empty subtitle failed to round trip: %v", err)
		}
		subtitle = body + " SRT"
		if err := results.UpdateSubtitle(ctx, order.OrderNo, "", subtitle); err != nil {
			t.Fatal(err)
		}
		if err := summaries.Create(ctx, &model.MeetingSummary{OrderNo: order.OrderNo, SummaryText: body}); err != nil {
			t.Fatal(err)
		}

		disabledResults := NewTranscriptionResultRepository(db, -1)
		disabledSummaries := NewMeetingSummaryRepository(db, -1)
		result, err = disabledResults.GetByOrderNo(ctx, order.OrderNo)
		if err != nil || result == nil || result.SubtitleText == nil || *result.SubtitleText != subtitle {
			t.Fatalf("compressed subtitle failed to round trip with compression disabled: %v", err)
		}
		summary, err := disabledSummaries.GetByOrderNo(ctx, order.OrderNo)
		if err != nil || summary == nil || summary.SummaryText != body {
			t.Fatalf("compressed summary failed to round trip with compression disabled: %v", err)
		}
		var summaryType string
		if err := db.QueryRow(`SELECT typeof(subtitle_text), typeof(summary_text)
			FROM transcription_results JOIN meeting_summaries USING(order_no)
			WHERE order_no = ?`, order.OrderNo).Scan(&subtitleType, &summaryType); err != nil {
			t.Fatal(err)
		}
		if subtitleType != "blob" || summaryType != "blob" {
			t.Fatalf("stored subtitle and summary types = %q, %q", subtitleType, summaryType)
		}
		if err := disabledResults.UpdateSubtitle(ctx, order.OrderNo, "", subtitle); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow("SELECT typeof(subtitle_text) FROM transcription_results WHERE order_no = ?", order.OrderNo).Scan(&subtitleType); err != nil || subtitleType != "text" {
			t.Fatalf("disabled compression storage = %q, err = %v", subtitleType, err)
		}
	}
}

func TestDecodeResultBodyRejectsCorruptGzip(t *testing.T) {
	if _, err := decodeResultBody([]byte{0x1f, 0x8b, 0x08}); err == nil {
		t.Fatal("accepted an incomplete gzip stream")
	}
}
