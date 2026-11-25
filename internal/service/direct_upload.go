package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"vrec/internal/model"
	"vrec/internal/repository"
)

const directUploadURLLifetime = time.Hour

var (
	ErrDirectUploadUnavailable = errors.New("upload session is disabled, expired or not found")
	ErrDirectUploadNotReady    = errors.New("uploaded object is missing, changed or has an unexpected size")
	ErrDirectUploadAudio       = errors.New("uploaded object is not valid audio")
	errDirectUploadMismatch    = errors.New("S3 object size or ETag did not match the upload")
)

type DirectUploadTicket struct {
	Enabled bool        `json:"enabled"`
	ID      uuid.UUID   `json:"upload_id,omitempty"`
	URL     string      `json:"url,omitempty"`
	Headers http.Header `json:"headers,omitempty"`
}

func (s *OrderService) BeginDirectUpload(ctx context.Context, storage *S3Service, ownerID int64, filename string, size int64) (*DirectUploadTicket, error) {
	if storage == nil || storage.uploadPresigner == nil {
		return &DirectUploadTicket{}, nil
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate upload UUID: %w", err)
	}
	url, headers, err := storage.signDirectUpload(ctx, id, size, directUploadURLLifetime)
	if err != nil {
		return nil, fmt.Errorf("sign direct upload: %w", err)
	}
	upload := repository.DirectUpload{
		ID: id, OwnerID: ownerID, Filename: filename, SizeBytes: size,
		ExpiresAt: time.Now().UTC().Add(24 * time.Hour),
	}
	if err := s.orderRepo.SaveDirectUpload(ctx, upload); err != nil {
		return nil, fmt.Errorf("save upload session: %w", err)
	}
	return &DirectUploadTicket{Enabled: true, ID: id, URL: url, Headers: headers}, nil
}

func (s *OrderService) CompleteDirectUpload(ctx context.Context, storage *S3Service, audio *AudioService, ownerID int64, id uuid.UUID) (*model.Order, error) {
	if storage == nil || storage.uploadPresigner == nil {
		return nil, ErrDirectUploadUnavailable
	}
	session, err := s.orderRepo.FindDirectUpload(ctx, id, ownerID)
	if err != nil {
		return nil, err
	}
	if session == nil || !time.Now().Before(session.ExpiresAt) {
		return nil, ErrDirectUploadUnavailable
	}
	order, err := s.orderRepo.GetByOrderNo(ctx, id)
	if err != nil || order != nil {
		return order, err
	}

	etag, err := storage.checkDirectUpload(ctx, id, session.SizeBytes)
	if err != nil {
		if errors.Is(err, errDirectUploadMismatch) || isDirectUploadConflict(err) {
			return nil, ErrDirectUploadNotReady
		}
		return nil, fmt.Errorf("inspect staged audio: %w", err)
	}

	// Give each attempt its own object so a losing insert can clean up safely.
	key := storage.GenerateKeyWithFilename("audio", session.Filename)
	keepObject := false
	defer func() {
		if keepObject {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := storage.deleteDirectUploadObject(cleanup, key); err != nil {
			s.logger.Warn("delete unclaimed direct upload copy failed", zap.String("upload_id", id.String()), zap.Error(err))
		}
	}()
	if err := storage.copyDirectUpload(ctx, id, etag, key); err != nil {
		if isDirectUploadConflict(err) {
			return nil, ErrDirectUploadNotReady
		}
		return nil, fmt.Errorf("copy staged audio: %w", err)
	}

	object, err := storage.openDirectUpload(ctx, key, session.SizeBytes)
	if err != nil {
		return nil, fmt.Errorf("open copied audio: %w", err)
	}
	defer object.Close()
	info, err := audio.ParseFromReader(ctx, io.LimitReader(object, session.SizeBytes+1), session.Filename)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", ErrDirectUploadAudio, err)
	}
	if info.Size != session.SizeBytes {
		return nil, ErrDirectUploadNotReady
	}
	if err := audio.ValidateAudio(info); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDirectUploadAudio, err)
	}

	objectURL, expiry, err := storage.GeneratePresignedURL(ctx, key, time.Duration(storage.cfg.URLExpireDays)*24*time.Hour)
	if err != nil {
		return nil, err
	}
	result := &UploadResult{Key: key, URL: objectURL, ExpiresAt: expiry, SizeBytes: info.Size}
	order = newOrder(id, ownerID, objectURL, model.OrderSourceStream, info, false, false, "", result)
	err = s.orderRepo.CreateFromDirectUpload(ctx, order)
	if err == nil {
		keepObject = true
		return order, nil
	}

	lookup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	existing, lookupErr := s.orderRepo.GetByOrderNo(lookup, id)
	// Keep the object if the insert outcome is unknown.
	keepObject = lookupErr != nil || (existing != nil && existing.S3Key == key)
	if existing != nil {
		return existing, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrDirectUploadUnavailable
	}
	return nil, fmt.Errorf("create order for direct upload: %w", err)
}

func isDirectUploadConflict(err error) bool {
	var response interface{ HTTPStatusCode() int }
	if !errors.As(err, &response) {
		return false
	}
	status := response.HTTPStatusCode()
	return status == http.StatusNotFound || status == http.StatusPreconditionFailed
}
