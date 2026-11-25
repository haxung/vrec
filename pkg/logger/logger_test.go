package logger

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"vrec/internal/config"
)

func TestConfiguredLevelAndRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	log, err := NewLogger(&config.LoggerConfig{
		Level: "warn", Format: "console", Path: path, MaxSize: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	log.Info("filtered")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("filtered message created log file: %v", err)
	}

	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	log.Warn("second")
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(current, []byte("\twarn\tsecond")) || len(current) > 1024 {
		t.Fatal("expected console output for the second warning in the current file")
	}
	backups, err := filepath.Glob(filepath.Join(filepath.Dir(path), "app-*.log"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one rotated file, got %v, %v", backups, err)
	}
}
