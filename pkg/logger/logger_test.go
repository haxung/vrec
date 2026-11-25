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

func TestLogRouting(t *testing.T) {
	for _, test := range []struct {
		name       string
		file       bool
		level      string
		stderrInfo bool
		stderrWarn bool
		fileInfo   bool
		fileWarn   bool
	}{
		{name: "stderr only", level: "info", stderrInfo: true, stderrWarn: true},
		{name: "rotating file", file: true, level: "info", stderrWarn: true, fileInfo: true, fileWarn: true},
		{name: "error threshold", file: true, level: "error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			stderr, err := os.Create(filepath.Join(dir, "stderr"))
			if err != nil {
				t.Fatal(err)
			}
			original := os.Stderr
			os.Stderr = stderr
			t.Cleanup(func() {
				os.Stderr = original
				stderr.Close()
			})

			cfg := config.LoggerConfig{Level: test.level}
			if test.file {
				cfg.Path = filepath.Join(dir, "app.log")
			}
			log, err := NewLogger(&cfg)
			if err != nil {
				t.Fatal(err)
			}
			log.Info("ordinary-request")
			log.Warn("request-warning")
			log.Error("request-error")

			check := func(path string, info, warn bool) {
				t.Helper()
				body, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(body, []byte("ordinary-request")) != info ||
					bytes.Contains(body, []byte("request-warning")) != warn ||
					!bytes.Contains(body, []byte("request-error")) {
					t.Fatalf("unexpected logs in %s: %s", path, body)
				}
			}
			check(stderr.Name(), test.stderrInfo, test.stderrWarn)
			if test.file {
				check(cfg.Path, test.fileInfo, test.fileWarn)
			}
		})
	}
}
