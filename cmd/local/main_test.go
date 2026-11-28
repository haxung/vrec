package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"vrec/internal/config"
	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/internal/service"
)

func TestFindAudioFilesRejectsConflictingOutputs(t *testing.T) {
	for _, second := range []string{"recording.wav", "recording_raw.mp3"} {
		t.Run(second, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"recording.mp3", second} {
				if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := findAudioFiles(dir, t.TempDir(), false, nil); err == nil {
				t.Fatal("expected output collision to be rejected")
			}
		})
	}
}

func TestFindAudioFilesRejectsPriorOutputCollision(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(t.TempDir(), "recording.m4a")
	previous := filepath.Join(t.TempDir(), "recording.mp3")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "recording.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	state := map[string]repository.BatchFile{previous: {AudioPath: previous}}
	if _, err := findAudioFiles(input, dir, false, state); err == nil {
		t.Fatal("expected collision with previously processed recording")
	}
}

func TestBatchStoreAndReadOnlyViewer(t *testing.T) {
	dir := t.TempDir()
	filename := filepath.Join(dir, batchDBName)
	store, err := repository.OpenBatchStore(t.Context(), filename, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	entry := repository.BatchFile{
		AudioPath: filepath.Join(dir, "recording.m4a"),
		S3Key:     "sample-audio-reference", TaskID: "sample-task",
		Status: model.OrderStatusProcessing,
	}
	if err := store.Save(t.Context(), entry); err != nil {
		t.Fatal(err)
	}

	viewStore, err := repository.OpenBatchStore(t.Context(), filename, true)
	if err != nil {
		t.Fatal(err)
	}
	defer viewStore.Close()
	if err := viewStore.Save(t.Context(), entry); err == nil {
		t.Fatal("viewer database is writable")
	}
	state, err := viewStore.Load(t.Context())
	saved := state[entry.AudioPath]
	if err != nil || saved.ID == 0 || saved.S3Key != entry.S3Key || saved.TaskID != entry.TaskID || saved.Status != entry.Status {
		t.Fatalf("checkpoint missing after reopening: %v", err)
	}
	entry.Status = model.OrderStatusSuccess
	if err := store.Save(t.Context(), entry); err != nil {
		t.Fatal(err)
	}
	const transcript = "<script>synthetic transcript</script>"
	if err := os.WriteFile(filepath.Join(dir, "recording.txt"), []byte(transcript), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const host = "127.0.0.1:18082"
	handler := batchViewer(viewStore, root, host, nil)
	request := func(method, address string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(method, address, nil))
		return res
	}
	res := request(http.MethodGet, "http://"+host+"/?status=success")
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "recording.m4a") ||
		!strings.Contains(res.Body.String(), "已完成") || strings.Contains(res.Body.String(), entry.S3Key) {
		t.Fatal("unexpected batch listing")
	}
	res = request(http.MethodGet, "http://"+host+"/files/1/0")
	if res.Code != http.StatusOK || res.Body.String() != transcript || !strings.HasPrefix(res.Header().Get("Content-Type"), "text/plain") {
		t.Fatal("artifact must render as plain text")
	}
	if res := request(http.MethodPost, "http://"+host+"/"); res.Code != http.StatusMethodNotAllowed {
		t.Fatal("panel accepted a write request")
	}
	if res := request(http.MethodGet, "http://example.test/"); res.Code != http.StatusForbidden {
		t.Fatal("panel accepted a different host")
	}
	external := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(external, []byte(transcript), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(dir, "recording_raw.txt")); err != nil {
		t.Fatal(err)
	}
	if res := request(http.MethodGet, "http://"+host+"/files/1/1"); res.Code != http.StatusNotFound {
		t.Fatal("panel served a file outside the output directory")
	}
}

func TestResumeCompletedASRTaskWithoutStorage(t *testing.T) {
	const resultURL = "https://example.test/transcript.json"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/tasks/saved-task" {
			t.Error("expected only the saved task status query")
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"output":{"task_status":"SUCCEEDED","results":[{"transcription_url":"` + resultURL + `"}]}}`))
	}))
	defer server.Close()

	transcriber := batchTranscriber{
		asr: service.NewASRService(&config.ASRConfig{APIURL: server.URL}, zap.NewNop()),
	}
	task := fileTask{state: &repository.BatchFile{TaskID: "saved-task", S3Key: "saved-object"}}
	got, err := transcriber.transcriptionURL(t.Context(), task)
	if err != nil || got != resultURL {
		t.Fatalf("could not resume saved ASR task: %v", err)
	}
}

func TestLocalWorkbenchImportsStartsAndCancels(t *testing.T) {
	input, output := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "recording.wav"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := repository.OpenBatchStore(t.Context(), filepath.Join(output, batchDBName), false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	imported, err := importAudioFiles(t.Context(), store, &config.Config{Input: config.InputConfig{Path: input}}, output)
	if err != nil || len(imported) != 1 {
		t.Fatalf("could not import recording: %v", err)
	}
	state, err := store.Get(t.Context(), 1)
	if err != nil || state.Status != model.OrderStatusPending || state.TaskID != "" {
		t.Fatal("import unexpectedly started work")
	}

	started := make(chan struct{})
	stopped := make(chan error, 1)
	log := zap.NewNop()
	transcriber := batchTranscriber{store: store, log: log}
	controller := newBatchController(t.Context(), store, imported, 1, func(ctx context.Context, task fileTask) error {
		close(started)
		<-ctx.Done()
		err := transcriber.runTask(ctx, task)
		stopped <- context.Cause(ctx)
		return err
	}, log)
	defer controller.close()
	root, err := os.OpenRoot(output)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const host = "127.0.0.1:18082"
	handler := batchViewer(store, root, host, controller)
	submit := func(method, path, token, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(url.Values{"csrf": {token}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	page := submit(http.MethodGet, "/?id=1", "", "")
	match := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(page.Body.String())
	if page.Code != http.StatusOK || len(match) != 2 || !strings.Contains(page.Body.String(), "开始转写") {
		t.Fatal("details should offer the start action")
	}
	token := match[1]
	if res := submit(http.MethodPost, "/tasks/1/start", "", ""); res.Code != http.StatusForbidden {
		t.Fatal("start without CSRF token was accepted")
	}
	if res := submit(http.MethodPost, "/tasks/1/start", token, "https://example.test"); res.Code != http.StatusForbidden {
		t.Fatal("cross-origin start was accepted")
	}
	if res := submit(http.MethodPost, "/tasks/1/start", token, ""); res.Code != http.StatusSeeOther {
		t.Fatalf("start returned HTTP %d", res.Code)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not start")
	}
	if res := submit(http.MethodPost, "/tasks/1/start", token, ""); res.Code != http.StatusConflict {
		t.Fatal("duplicate start was accepted")
	}
	if res := submit(http.MethodPost, "/tasks/1/cancel", token, ""); res.Code != http.StatusSeeOther {
		t.Fatalf("cancel returned HTTP %d", res.Code)
	}
	select {
	case cause := <-stopped:
		if cause != errBatchCanceled {
			t.Fatal("worker received unexpected cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not cancel")
	}
	state, err = store.Get(t.Context(), 1)
	if err != nil || state.Status != model.OrderStatusCanceled {
		t.Fatal("canceled state was not persisted")
	}
}

func TestWorkbenchPagination(t *testing.T) {
	dir := t.TempDir()
	store, err := repository.OpenBatchStore(t.Context(), filepath.Join(dir, batchDBName), false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for i := 1; i <= 25; i++ {
		status := model.OrderStatusPending
		if i > 12 {
			status = model.OrderStatusFailed
		}
		record := repository.BatchFile{
			AudioPath: filepath.Join(dir, fmt.Sprintf("recording-%03d.wav", i)),
			Status:    status,
		}
		if err := store.Save(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	const host = "127.0.0.1:18082"
	handler := batchViewer(store, root, host, nil)
	for _, tc := range []struct {
		query string
		want  []string
		avoid string
	}{
		{"", []string{"第 1 / 3 页 · 共 25 条", "recording-025.wav", "recording-016.wav", `aria-label="上一页" aria-disabled="true"`, `href="/?page=3" aria-label="末页"`}, "recording-015.wav"},
		{"?page=2", []string{"第 2 / 3 页 · 共 25 条", "recording-015.wav", "recording-006.wav", `href="/" aria-label="上一页"`, `name="page" type="number" min="1" max="3" step="1" value="2"`}, "recording-016.wav"},
		{"?page=999", []string{"第 3 / 3 页 · 共 25 条", "recording-005.wav", `aria-label="下一页" aria-disabled="true"`}, "recording-006.wav"},
		{"?status=failed&page=2&id=13", []string{"第 2 / 2 页 · 共 13 条", "recording-013.wav", `href="/?status=failed" aria-label="上一页"`, `id=13&amp;page=2&amp;status=failed#batch-detail-title`, `name="status" value="failed"`}, "recording-012.wav"},
		{"?status=success", []string{"当前没有录音"}, `id="orders-pagination"`},
	} {
		t.Run(tc.query, func(t *testing.T) {
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "http://"+host+"/"+tc.query, nil))
			if res.Code != http.StatusOK {
				t.Fatalf("unexpected HTTP %d", res.Code)
			}
			body := res.Body.String()
			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
			if strings.Contains(body, tc.avoid) {
				t.Errorf("unexpected %q", tc.avoid)
			}
		})
	}
}
