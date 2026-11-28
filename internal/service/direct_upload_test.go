package service

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"go.uber.org/zap"

	"vrec/internal/config"
	"vrec/internal/repository"
)

func TestDirectUploadCompletion(t *testing.T) {
	ctx := t.Context()
	db, err := repository.NewDB(&config.DBConfig{Path: filepath.Join(t.TempDir(), "vrec.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "INSERT INTO accounts (id, username, password_hash) VALUES (1, 'alice', X'00'), (2, 'bob', X'00')"); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	objects := make(map[string][]byte)
	const etag = `"test-etag"`
	s3Server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			if source := r.Header.Get("X-Amz-Copy-Source"); source != "" {
				if r.Header.Get("X-Amz-Copy-Source-If-Match") != etag {
					w.WriteHeader(http.StatusPreconditionFailed)
					return
				}
				objects[r.URL.Path] = objects["/"+source]
				fmt.Fprint(w, "<CopyObjectResult><ETag>"+etag+"</ETag></CopyObjectResult>")
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			objects[r.URL.Path] = body
		case http.MethodHead, http.MethodGet:
			body, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", etag)
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			if r.Method == http.MethodGet {
				w.Write(body)
			}
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Server.Close()

	client := s3.NewFromConfig(aws.Config{
		Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("dummy", "dummy", ""),
		HTTPClient: s3Server.Client(),
	}, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(s3Server.URL)
		o.UsePathStyle = true
	})
	log := zap.NewNop()
	storage := &S3Service{
		cfg: &config.S3Config{Bucket: "recordings", URLExpireDays: 1}, s3Client: client,
		presigner: s3.NewPresignClient(client), uploadPresigner: s3.NewPresignClient(client),
	}
	repo := repository.NewOrderRepository(db)
	orders := NewOrderService(repo, nil, log)
	audio := NewAudioService(log)

	// One second of PCM WAV.
	wav := make([]byte, 44+16000)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], 8000)
	binary.LittleEndian.PutUint32(wav[28:], 16000)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], 16000)

	ticket, err := orders.BeginDirectUpload(ctx, storage, 1, "test.wav", int64(len(wav)))
	if err != nil || !ticket.Enabled || ticket.ID.Version() != 7 {
		t.Fatalf("create ticket: %+v, %v", ticket, err)
	}
	putURL, err := url.Parse(ticket.URL)
	if err != nil {
		t.Fatal(err)
	}
	signed := strings.Split(putURL.Query().Get("X-Amz-SignedHeaders"), ";")
	if !slices.Contains(signed, "content-length") || ticket.Headers.Get("Content-Length") != "" {
		t.Fatalf("expected S3 to verify the browser-managed length, got signed headers %v and client headers %v", signed, ticket.Headers)
	}
	if _, err := orders.CompleteDirectUpload(ctx, storage, audio, 2, ticket.ID); !errors.Is(err, ErrDirectUploadUnavailable) {
		t.Fatalf("other account completed upload: %v", err)
	}
	if _, err := orders.CompleteDirectUpload(ctx, storage, audio, 1, ticket.ID); !errors.Is(err, ErrDirectUploadNotReady) {
		t.Fatalf("missing upload: %v", err)
	}

	put, err := http.NewRequestWithContext(ctx, http.MethodPut, ticket.URL, bytes.NewReader(wav))
	if err != nil {
		t.Fatal(err)
	}
	put.Header = ticket.Headers
	resp, err := s3Server.Client().Do(put)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload status: %d", resp.StatusCode)
	}

	first, err := orders.CompleteDirectUpload(ctx, storage, audio, 1, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if first.OrderNo != ticket.ID || first.AudioDuration != 1 || strings.Contains(first.S3Key, "direct-uploads/") {
		t.Fatalf("unexpected order: %+v", first)
	}
	second, err := orders.CompleteDirectUpload(ctx, storage, audio, 1, ticket.ID)
	if err != nil || second.ID != first.ID || second.S3Key != first.S3Key {
		t.Fatalf("repeat created another order: %+v, %v", second, err)
	}
	if canceled, err := repo.CancelOrder(ctx, first.OrderNo); err != nil || !canceled {
		t.Fatalf("cancel order: %v, %v", canceled, err)
	}
	if deleted, err := repo.DeleteRecord(ctx, 1, first.OrderNo); err != nil || !deleted {
		t.Fatalf("delete record: %v, %v", deleted, err)
	}
	if _, err := orders.CompleteDirectUpload(ctx, storage, audio, 1, ticket.ID); !errors.Is(err, ErrDirectUploadUnavailable) {
		t.Fatalf("deleted order could be completed again: %v", err)
	}
}
