package service

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"

	"vrec/internal/config"
	"vrec/internal/model"
	"vrec/internal/repository"
)

func TestUploadAndCreateOrder(t *testing.T) {
	db, err := repository.NewDB(&config.DBConfig{Path: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "INSERT INTO accounts (id, username, password_hash) VALUES (1, 'example', X'00')"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name          string
		source        model.OrderSource
		owner         int64
		failPut       bool
		wantPersisted bool
		wantDelete    bool
	}{
		{name: "remote", source: model.OrderSourceRemote, owner: 1, wantPersisted: true},
		{name: "multipart", source: model.OrderSourceStream, owner: 1, wantPersisted: true},
		{name: "database rejects order", source: model.OrderSourceStream, owner: 2, wantDelete: true},
		{name: "storage rejects upload", source: model.OrderSourceRemote, owner: 1, failPut: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var putPath, deletedPath string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.Method {
				case http.MethodPut:
					putPath = r.URL.Path
					_, _ = io.Copy(io.Discard, r.Body)
					if tc.failPut {
						w.WriteHeader(http.StatusForbidden)
					}
				case http.MethodDelete:
					deletedPath = r.URL.Path
					w.WriteHeader(http.StatusNoContent)
				default:
					w.WriteHeader(http.StatusMethodNotAllowed)
				}
			}))
			defer server.Close()

			log := zap.NewNop()
			storage := NewS3Service(&config.Config{S3: config.S3Config{
				Endpoint: server.URL, Region: "us-east-1", Bucket: "recordings",
				AccessKey: "dummy", SecretKey: "dummy", URLExpireDays: 1,
			}}, log)
			repo := repository.NewOrderRepository(db)
			orders := NewOrderService(repo, nil, log)
			const original = "https://example.test/recording.wav"
			order, err := orders.UploadAndCreateOrder(t.Context(), storage, strings.NewReader("audio"), OrderUpload{
				OwnerID: tc.owner, Source: tc.source, OriginalURL: original, Filename: "recording.wav",
				Audio: &AudioInfo{Size: 5, Duration: 1}, NeedSubtitle: true,
			})
			switch {
			case tc.wantPersisted:
				if err != nil {
					t.Fatal(err)
				}
				stored, err := repo.GetByOrderNo(t.Context(), order.OrderNo)
				if err != nil || stored == nil {
					t.Fatalf("could not read created order: %v", err)
				}
				wantOriginal := original
				if tc.source == model.OrderSourceStream {
					wantOriginal = order.S3URL
				}
				if stored.Status != model.OrderStatusPending || stored.Source != tc.source ||
					stored.OriginalURL != wantOriginal || !stored.NeedSubtitle || stored.AudioDuration != 1 {
					t.Fatal("persisted order does not match upload")
				}
			case err == nil || errors.Is(err, ErrOrderAudioUpload) != tc.failPut:
				t.Fatalf("unexpected upload or persistence result: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			if putPath == "" || (deletedPath != "") != tc.wantDelete || (tc.wantDelete && putPath != deletedPath) {
				t.Fatal("unexpected object cleanup")
			}
		})
	}
}
