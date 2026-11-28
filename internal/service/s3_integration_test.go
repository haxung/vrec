//go:build integration

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"vrec/internal/config"

	"go.uber.org/zap"
)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func testS3Config() config.S3Config {
	return config.S3Config{
		Endpoint:      envOrDefault("S3_ENDPOINT", "http://127.0.0.1:9000"),
		AccessKey:     envOrDefault("S3_ACCESS_KEY", "admin"),
		SecretKey:     envOrDefault("S3_SECRET_KEY", "admin"),
		Bucket:        envOrDefault("S3_BUCKET", "vrec"),
		Region:        envOrDefault("S3_REGION", "auto"),
		URLExpireDays: 3,
	}
}

func TestS3Service_Upload(t *testing.T) {
	logger, _ := zap.NewDevelopment()
	svc := NewS3Service(&config.Config{
		S3: testS3Config(),
	}, logger)

	ctx := context.Background()
	key := svc.GenerateKeyWithFilename("test", "test.txt")
	content := "0~9A~Za~z"

	result, err := svc.Upload(ctx, key, bytes.NewReader([]byte(content)), int64(len(content)), "text/plain")
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}

	t.Logf("Key: %s", result.Key)
	t.Logf("Size: %d", result.SizeBytes)
	t.Logf("ContentType: %s", result.ContentType)
}

func TestS3Service_GeneratePresignedURL_15Seconds(t *testing.T) {
	logger, _ := zap.NewDevelopment()
	svc := NewS3Service(&config.Config{
		S3: testS3Config(),
	}, logger)

	ctx := context.Background()
	key := svc.GenerateKeyWithFilename("test", "test.txt")
	content := "0~9A~Za~z"

	_, err := svc.Upload(ctx, key, bytes.NewReader([]byte(content)), int64(len(content)), "text/plain")
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}

	url, expiresAt, err := svc.GeneratePresignedURL(ctx, key, 15*time.Second)
	if err != nil {
		t.Fatalf("generate presigned url failed: %v", err)
	}

	if url == "" {
		t.Fatal("expected a signed download URL")
	}
	t.Logf("ExpiresAt: %s", expiresAt)

	if !bytes.Contains([]byte(url), []byte("X-Amz-Expires=15")) {
		t.Errorf("URL should contain X-Amz-Expires=15")
	}
}

func TestS3Service_Download_WithExpiry(t *testing.T) {
	logger, _ := zap.NewDevelopment()
	svc := NewS3Service(&config.Config{
		S3: testS3Config(),
	}, logger)

	ctx := context.Background()
	key := svc.GenerateKeyWithFilename("test", "test.txt")
	content := "0~9A~Za~z"

	_, err := svc.Upload(ctx, key, bytes.NewReader([]byte(content)), int64(len(content)), "text/plain")
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}

	url, expiresAt, err := svc.GeneratePresignedURL(ctx, key, 15*time.Second)
	if err != nil {
		t.Fatalf("generate presigned url failed: %v", err)
	}
	t.Logf("Generated URL with 15s expiry, expires at: %s", expiresAt)

	t.Log("=== Before expiry ===")
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("download before expiry failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != content {
		t.Errorf("expected content %q, got %q", content, string(body))
	}
	t.Logf("Download before expiry succeeded, content: %s", string(body))

	// 等待预签名 URL 过期。
	t.Log("=== Waiting 16 seconds for URL to expire ===")
	time.Sleep(16 * time.Second)

	resp, err = http.Get(url)
	if err != nil {
		t.Logf("download after expiry failed (expected): %v", err)
		t.Log("=== PASS: URL expired as expected ===")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		t.Logf("download after expiry returned status %d (expected for expired URL)", resp.StatusCode)
		t.Log("=== PASS: URL expired as expected ===")
		return
	}

	body, _ = io.ReadAll(resp.Body)
	t.Errorf("download after expiry should have failed, got status %d and body %s", resp.StatusCode, string(body))
}

func TestS3Service_Download_UploadDownload(t *testing.T) {
	logger, _ := zap.NewDevelopment()
	svc := NewS3Service(&config.Config{
		S3: testS3Config(),
	}, logger)

	ctx := context.Background()
	key := svc.GenerateKeyWithFilename("test", "test.txt")
	content := "Hello S3 Download!"

	_, err := svc.Upload(ctx, key, bytes.NewReader([]byte(content)), int64(len(content)), "text/plain")
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}

	data, err := svc.Download(ctx, key)
	if err != nil {
		t.Fatalf("download failed: %v", err)
	}

	if string(data) != content {
		t.Errorf("expected content %q, got %q", content, string(data))
	}

	t.Logf("Download succeeded, content: %s", string(data))
}

func TestS3Service_Download_NotFound(t *testing.T) {
	logger, _ := zap.NewDevelopment()
	svc := NewS3Service(&config.Config{
		S3: testS3Config(),
	}, logger)

	ctx := context.Background()
	_, err := svc.Download(ctx, "nonexistent-key-12345")

	if err == nil {
		t.Error("expected error for nonexistent key, got nil")
	} else {
		t.Logf("Expected error: %v", err)
	}
}
