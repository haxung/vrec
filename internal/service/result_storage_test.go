package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"vrec/internal/config"
	"vrec/internal/model"
	"vrec/internal/repository"
)

func TestLargeTranscriptionAndSubtitleWithoutS3(t *testing.T) {
	ctx := t.Context()
	db, err := repository.NewDB(&config.DBConfig{Path: filepath.Join(t.TempDir(), "vrec.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	orders := repository.NewOrderRepository(db)
	order := &model.Order{OrderNo: uuid.New(), Status: model.OrderStatusPending}
	if err := orders.Create(ctx, order); err != nil {
		t.Fatal(err)
	}
	if changed, err := orders.MarkProcessing(ctx, order.OrderNo, "test-task"); err != nil || !changed {
		t.Fatalf("mark processing: changed=%v err=%v", changed, err)
	}

	text := strings.Repeat("会议转写内容", 1<<16)
	body := fmt.Sprintf(`{"transcripts":[{"sentences":[{"begin_time":0,"end_time":1000,"text":%q}]}]}`, text)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, body)
	}))
	defer server.Close()

	log := zap.NewNop()
	worker := NewASRWorker(NewOrderService(orders, nil, log), nil, nil, log)
	worker.handleSuccess(ctx, order, server.URL)
	savedOrder, err := orders.GetByOrderNo(ctx, order.OrderNo)
	if err != nil || savedOrder == nil || savedOrder.Status != model.OrderStatusSuccess {
		t.Fatalf("order was not completed: %v, %v", savedOrder, err)
	}

	results := repository.NewTranscriptionResultRepository(db)
	result, err := results.GetByOrderNo(ctx, order.OrderNo)
	if err != nil || result == nil || result.ResultS3Key != "" || result.ResultText != body {
		t.Fatalf("transcription was not saved in SQLite: %v", err)
	}

	subtitles := NewSubtitleService(nil, results, log)
	result, err = subtitles.GenerateSubtitle(ctx, order.OrderNo)
	if err != nil || result == nil || result.SubtitleS3Key != "" {
		t.Fatalf("generate subtitle: %v", err)
	}
	got, err := subtitles.GetSubtitleContent(ctx, order.OrderNo)
	if want := "1\n00:00:00,000 --> 00:00:01,000\n" + text + "\n\n"; err != nil || got != want {
		t.Fatalf("subtitle was not saved in SQLite: %v", err)
	}
}
