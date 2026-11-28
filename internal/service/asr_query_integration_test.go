//go:build integration

package service

import (
	"context"
	"flag"
	"testing"

	"vrec/internal/config"

	"go.uber.org/zap"
)

var (
	queryTaskID = flag.String("task_id", "", "ASR Task ID to query")
)

func TestASRStatusAndDownload(t *testing.T) {
	if *asrAPIKey == "" {
		t.Fatal("asr-api-key flag is required")
	}
	if *queryTaskID == "" {
		t.Fatal("task_id flag is required")
	}

	logger, _ := zap.NewDevelopment()
	svc := NewASRService(&config.ASRConfig{
		APIKey: *asrAPIKey,
		APIURL: *asrAPIURL,
	}, logger)

	ctx := context.Background()

	status, resultURL, err := svc.GetStatus(ctx, *queryTaskID)
	if err != nil {
		t.Fatalf("GetStatus failed: %v", err)
	}

	t.Logf("TaskID: %s, Status: %s", *queryTaskID, status)

	if status == TaskStatusSUCCEEDED {
		body, err := DownloadTranscription(ctx, resultURL)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("Downloaded %d bytes", len(body))
	}
}
