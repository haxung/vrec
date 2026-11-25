package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"vrec/internal/model"
)

type ASRWorker struct {
	orderService *OrderService
	asrService   *ASRService
	s3Service    *S3Service

	logger *zap.Logger
}

func NewASRWorker(orderService *OrderService, asrService *ASRService, s3Service *S3Service, logger *zap.Logger) *ASRWorker {
	return &ASRWorker{
		orderService: orderService,
		asrService:   asrService,
		s3Service:    s3Service,

		logger: logger,
	}
}

func (w *ASRWorker) Start(ctx context.Context) {
	w.logger.Info("asr worker started")
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	defer w.logger.Info("asr worker stopped")

	for {
		w.poll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *ASRWorker) poll(ctx context.Context) {
	orders, err := w.orderService.GetRecoverableOrders(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.logger.Error("failed to load recoverable orders", zap.Error(err))
		}
		return
	}
	for _, order := range orders {
		if ctx.Err() != nil {
			return
		}
		attempt, cancel := context.WithTimeout(ctx, 30*time.Second)
		w.process(attempt, order)
		cancel()
	}
}

func (w *ASRWorker) process(ctx context.Context, order *model.Order) {
	if order.TaskID == "" {
		w.submit(ctx, order)
		return
	}

	status, resultURL, err := w.asrService.GetStatus(ctx, order.TaskID)
	if err != nil {
		w.logger.Warn("failed to query ASR task", zap.String("order_no", order.OrderNo.String()), zap.String("task_id", order.TaskID), zap.Error(err))
		return
	}
	switch status {
	case TaskStatusSUCCEEDED:
		w.handleSuccess(ctx, order, resultURL)
	case TaskStatusFAILED, TaskStatusCANCELED:
		w.logger.Warn("ASR task ended without transcription",
			zap.String("order_no", order.OrderNo.String()), zap.String("task_id", order.TaskID), zap.String("task_status", status))
		w.handleFailed(ctx, order.OrderNo)
	}
}

func (w *ASRWorker) submit(ctx context.Context, order *model.Order) {
	audioURL, err := w.s3Service.GeneratePresignedURLByS3Key(ctx, order.S3Key)
	if err != nil {
		w.logger.Warn("failed to sign queued audio", zap.String("order_no", order.OrderNo.String()), zap.Error(err))
		return
	}
	task, err := w.asrService.Transcribe(ctx, &TranscribeRequest{
		AudioURL: audioURL, CallbackURL: w.asrService.GetCallbackURL(), OrderNo: order.OrderNo,
	})
	if err != nil {
		w.logger.Warn("failed to submit queued order", zap.String("order_no", order.OrderNo.String()), zap.Error(err))
		var rejected *asrSubmitHTTPError
		if errors.As(err, &rejected) && rejected.status >= 400 && rejected.status < 500 &&
			rejected.status != http.StatusRequestTimeout && rejected.status != http.StatusTooManyRequests {
			w.handleFailed(ctx, order.OrderNo)
		}
		return
	}

	// Save accepted task IDs during shutdown.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	changed, err := w.orderService.MarkProcessing(saveCtx, order.OrderNo, task.TaskID)
	if err != nil {
		w.logger.Error("failed to save ASR task ID", zap.String("order_no", order.OrderNo.String()), zap.Error(err))
	}
	if err == nil && !changed {
		if err := w.asrService.CancelTask(saveCtx, task.TaskID); err != nil {
			w.logger.Warn("failed to cancel unused ASR task", zap.Error(err))
		}
	}
}

func (w *ASRWorker) handleSuccess(ctx context.Context, order *model.Order, resultURL string) {
	resultText, err := w.downloadTranscription(ctx, resultURL)
	if err != nil {
		w.logger.Error("failed to download transcription",
			zap.String("order_no", order.OrderNo.String()),
			zap.Error(err),
		)
		return
	}

	s3Key := w.s3Service.GenerateKeyWithFilename("transcription", "transcription.json")
	_, err = w.s3Service.Upload(ctx, s3Key, bytes.NewReader([]byte(resultText)), int64(len(resultText)), "application/json")
	if err != nil {
		if len(resultText) >= 1<<20 {
			w.logger.Error("failed to upload large transcription", zap.String("order_no", order.OrderNo.String()),
				zap.Int("size", len(resultText)), zap.Error(err))
			return
		}
		w.logger.Warn("failed to upload transcription, saving in SQLite", zap.String("order_no", order.OrderNo.String()), zap.Error(err))
		s3Key = ""
	}

	completed, err := w.orderService.CompleteOrder(ctx, order.OrderNo, s3Key, resultText)
	if err != nil {
		w.logger.Error("failed to complete order", zap.String("order_no", order.OrderNo.String()), zap.Error(err))
		return
	}
	if !completed {
		return
	}

	if order.CallbackURL != "" {
		w.deliverCallback(ctx, order, s3Key, resultText)
	}

	w.logger.Info("asr task succeeded",
		zap.String("order_no", order.OrderNo.String()),
		zap.String("s3_key", s3Key),
	)
}

func (w *ASRWorker) downloadTranscription(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download transcription: HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	if len(bytes.TrimSpace(body)) == 0 {
		return "", errors.New("empty transcription result")
	}
	return string(body), nil
}

func (w *ASRWorker) deliverCallback(ctx context.Context, order *model.Order, s3Key string, resultText string) {
	content := resultText
	if content == "" && s3Key != "" {
		presignedURL, err := w.s3Service.GeneratePresignedURLByS3Key(ctx, s3Key)
		if err == nil && presignedURL != "" {
			content, _ = w.downloadTranscription(ctx, presignedURL)
		}
	}

	var asrResult model.TranscriptionResponse
	if err := json.Unmarshal([]byte(content), &asrResult); err != nil {
		callbackPayload := map[string]interface{}{
			"order_no":          order.OrderNo.String(),
			"status":            "success",
			"result_text":       content,
			"need_subtitle":     order.NeedSubtitle,
			"need_meeting_note": order.NeedMeetingNote,
		}
		body, _ := json.Marshal(callbackPayload)
		w.sendCallback(ctx, order, body)
		return
	}

	callbackPayload := map[string]interface{}{
		"order_no":          order.OrderNo.String(),
		"status":            "success",
		"file_url":          asrResult.FileURL,
		"properties":        asrResult.Properties,
		"transcripts":       asrResult.Transcripts,
		"need_subtitle":     order.NeedSubtitle,
		"need_meeting_note": order.NeedMeetingNote,
	}

	body, err := json.Marshal(callbackPayload)
	if err != nil {
		w.logger.Error("failed to marshal callback payload",
			zap.String("order_no", order.OrderNo.String()),
			zap.Error(err),
		)
		return
	}

	w.sendCallback(ctx, order, body)
}

func (w *ASRWorker) sendCallback(ctx context.Context, order *model.Order, body []byte) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, order.CallbackURL, bytes.NewReader(body))
	if err != nil {
		w.logger.Error("failed to create callback request",
			zap.String("order_no", order.OrderNo.String()),
			zap.Error(err),
		)
		return
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.logger.Error("failed to deliver callback",
			zap.String("order_no", order.OrderNo.String()),
			zap.String("callback_url", order.CallbackURL),
			zap.Error(err),
		)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		w.logger.Info("callback delivered successfully",
			zap.String("order_no", order.OrderNo.String()),
			zap.String("callback_url", order.CallbackURL),
		)
	} else {
		w.logger.Warn("callback returned non-200 status",
			zap.String("order_no", order.OrderNo.String()),
			zap.String("callback_url", order.CallbackURL),
			zap.Int("status", resp.StatusCode),
		)
	}
}

func (w *ASRWorker) handleFailed(ctx context.Context, orderNo uuid.UUID) {
	if err := w.orderService.UpdateStatus(ctx, orderNo, model.OrderStatusFailed); err != nil {
		w.logger.Error("failed to update order status",
			zap.String("order_no", orderNo.String()),
			zap.Error(err),
		)
		return
	}

	w.logger.Info("asr task failed", zap.String("order_no", orderNo.String()))
}
