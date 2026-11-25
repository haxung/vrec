package repository

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"vrec/internal/config"
	"vrec/internal/model"
)

func TestArtifactQueueRecovery(t *testing.T) {
	ctx := t.Context()
	cfg := &config.DBConfig{Path: filepath.Join(t.TempDir(), "vrec.db")}
	db, err := NewDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	repo := NewOrderRepository(db)
	order := &model.Order{OrderNo: uuid.New(), Status: model.OrderStatusSuccess}
	if err := repo.Create(ctx, order); err != nil {
		t.Fatal(err)
	}
	kind := ArtifactMeetingNotes
	if status, err := repo.EnqueueArtifact(ctx, order.OrderNo, kind); err != nil || status != ArtifactQueued {
		t.Fatalf("enqueue: %s, %v", status, err)
	}

	now := time.Now()
	claim, err := repo.ClaimArtifact(ctx, kind, now, time.Minute)
	if err != nil || claim == nil || claim.OrderNo != order.OrderNo {
		t.Fatalf("claim: %v, %v", claim, err)
	}
	if status, err := repo.EnqueueArtifact(ctx, order.OrderNo, kind); err != nil || status != ArtifactProcessing {
		t.Fatalf("duplicate enqueue: %s, %v", status, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = NewDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	repo = NewOrderRepository(db)
	if status, err := repo.ArtifactStatus(ctx, order.OrderNo, kind); err != nil || status != ArtifactProcessing {
		t.Fatalf("status after reopen: %s, %v", status, err)
	}
	if next, err := repo.ClaimArtifact(ctx, kind, now.Add(time.Second), time.Minute); err != nil || next != nil {
		t.Fatalf("unexpired lease claimed twice: %v, %v", next, err)
	}
	recovered, err := repo.ClaimArtifact(ctx, kind, now.Add(2*time.Minute), time.Minute)
	if err != nil || recovered == nil || recovered.OrderNo != order.OrderNo || recovered.Lease == claim.Lease {
		t.Fatalf("recover expired lease: %v, %v", recovered, err)
	}
	if err := repo.FinishArtifact(ctx, kind, claim, ArtifactSuccess); err != nil {
		t.Fatal(err)
	}
	if status, err := repo.ArtifactStatus(ctx, order.OrderNo, kind); err != nil || status != ArtifactProcessing {
		t.Fatalf("expired claim overwrote the new one: %s, %v", status, err)
	}
	if err := repo.FinishArtifact(ctx, kind, recovered, ArtifactFailed); err != nil {
		t.Fatal(err)
	}
	if status, err := repo.EnqueueArtifact(ctx, order.OrderNo, kind); err != nil || status != ArtifactQueued {
		t.Fatalf("retry failed job: %s, %v", status, err)
	}
	retry, err := repo.ClaimArtifact(ctx, kind, now.Add(3*time.Minute), time.Minute)
	if err != nil || retry == nil {
		t.Fatalf("claim retry: %v, %v", retry, err)
	}
	if err := repo.FinishArtifact(ctx, kind, retry, ArtifactSuccess); err != nil {
		t.Fatal(err)
	}
	if status, err := repo.EnqueueArtifact(ctx, order.OrderNo, kind); err != nil || status != ArtifactSuccess {
		t.Fatalf("completed job was requeued: %s, %v", status, err)
	}
}
