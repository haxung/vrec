package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/internal/web"
)

var batchStatuses = []struct {
	Value model.OrderStatus
	Label string
}{
	{"", "全部"},
	{model.OrderStatusPending, "待处理"},
	{model.OrderStatusProcessing, "处理中"},
	{model.OrderStatusSuccess, "已完成"},
	{model.OrderStatusFailed, "失败"},
	{model.OrderStatusCanceled, "已取消"},
}

func serveViewer(ctx context.Context, store *repository.BatchStore, outputDir string, port int, controller *batchController) error {
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return err
	}
	defer root.Close()
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer listener.Close()
	host := listener.Addr().String()
	fmt.Printf("http://%s/\n", host)
	server := &http.Server{
		Handler:           batchViewer(store, root, host, controller),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			server.Close()
		}
	})
	err = server.Serve(listener)
	if !stop() {
		<-stopped
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

type batchRow struct {
	ID                                          int64
	Name, Path, Status, State, Failure, Updated string
	Start, Cancel                               bool
	Artifacts                                   []batchArtifact
}

type batchArtifact struct {
	Kind  int
	Label string
}

func batchViewer(store *repository.BatchStore, root *os.Root, host string, controller *batchController) http.Handler {
	mux := http.NewServeMux()
	csrf := rand.Text()
	web.RegisterAppearance(mux)
	mux.HandleFunc("GET /local.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = io.WriteString(w, batchCSS)
	})
	if controller != nil {
		mux.HandleFunc("POST /tasks/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			if r.ParseForm() != nil || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(csrf)) != 1 {
				http.Error(w, "请刷新后再操作", http.StatusForbidden)
				return
			}
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id < 1 {
				http.NotFound(w, r)
				return
			}
			switch r.PathValue("action") {
			case "start":
				err = controller.start(r.Context(), id)
			case "cancel":
				err = controller.cancel(id)
			default:
				http.NotFound(w, r)
				return
			}
			switch {
			case errors.Is(err, sql.ErrNoRows):
				http.NotFound(w, r)
			case errors.Is(err, errBatchConflict):
				http.Error(w, "任务状态已变化，请刷新后再操作", http.StatusConflict)
			case err != nil:
				http.Error(w, "无法更新任务", http.StatusInternalServerError)
			default:
				status := model.OrderStatus(r.PostForm.Get("status"))
				if batchStatusLabel(status) == "" {
					status = ""
				}
				page, _ := strconv.Atoi(r.PostForm.Get("page"))
				http.Redirect(w, r, batchURL(status, page, id, -1), http.StatusSeeOther)
			}
		})
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		status := model.OrderStatus(r.URL.Query().Get("status"))
		if batchStatusLabel(status) == "" {
			http.Error(w, "无效状态", http.StatusBadRequest)
			return
		}
		pageNumber := 1
		if value := r.URL.Query().Get("page"); value != "" {
			number, err := strconv.Atoi(value)
			if err != nil || number < 1 {
				http.Error(w, "无效页码", http.StatusBadRequest)
				return
			}
			pageNumber = number
		}
		const pageSize = 10
		page, err := store.Page(r.Context(), string(status), pageNumber, pageSize)
		if err != nil {
			http.Error(w, "无法读取批处理记录", http.StatusInternalServerError)
			return
		}
		rows := make([]batchRow, 0, len(page.Files))
		for _, f := range page.Files {
			rows = append(rows, makeBatchRow(f, root, controller))
		}
		data := map[string]any{
			"Rows": rows, "Status": status, "Options": batchStatuses, "CSRF": csrf,
			"Page": page.Number, "TotalPages": page.TotalPages, "Total": page.Total,
			"Previous": page.Number - 1, "Next": page.Number + 1,
		}
		if value := r.URL.Query().Get("id"); value != "" {
			id, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			f, err := store.Get(r.Context(), id)
			if errors.Is(err, sql.ErrNoRows) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				http.Error(w, "无法读取录音详情", http.StatusInternalServerError)
				return
			}
			data["Selected"] = makeBatchRow(f, root, controller)
			if kind, err := strconv.Atoi(r.URL.Query().Get("kind")); err == nil && kind >= 0 && kind < len(outputNames("")) {
				const maxPreview = 128 << 10
				if file, _, err := openArtifact(root, outputNames(f.AudioPath)[kind]); err == nil {
					content, err := io.ReadAll(io.LimitReader(file, maxPreview+1))
					file.Close()
					if err == nil {
						data["Preview"] = string(content[:min(len(content), maxPreview)])
						data["PreviewKind"] = kind
						data["HasPreview"] = true
						data["Truncated"] = len(content) > maxPreview
					}
				}
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = batchPage.Execute(w, data)
	})
	mux.HandleFunc("GET /files/{id}/{kind}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		kind, kindErr := strconv.Atoi(r.PathValue("kind"))
		if err != nil || kindErr != nil || kind < 0 || kind >= len(outputNames("")) {
			http.NotFound(w, r)
			return
		}
		path, err := store.AudioPath(r.Context(), id)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "无法读取批处理记录", http.StatusInternalServerError)
			return
		}
		name := outputNames(path)[kind]
		file, info, err := openArtifact(root, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		http.ServeContent(w, r, name, info.ModTime(), file)
	})

	origin := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "无效访问地址", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; font-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		if err := origin.Check(r); err != nil {
			http.Error(w, "无效请求来源", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func batchStatusLabel(status model.OrderStatus) string {
	for _, option := range batchStatuses {
		if option.Value == status {
			return option.Label
		}
	}
	return ""
}

func makeBatchRow(f repository.BatchFile, root *os.Root, controller *batchController) batchRow {
	row := batchRow{ID: f.ID, Name: filepath.Base(f.AudioPath), Path: f.AudioPath,
		Status: batchStatusLabel(f.Status), State: string(f.Status), Failure: f.Failure,
		Updated: f.UpdatedAt.Local().Format("2006-01-02 15:04:05")}
	if controller != nil {
		row.Cancel, row.Start = controller.status(f)
		if row.Cancel && f.Status == model.OrderStatusPending {
			row.Status = "排队中"
		}
	}
	names := outputNames(f.AudioPath)
	for i, label := range []string{"转写", "原始结果", "纪要"} {
		if info, err := root.Lstat(names[i]); err == nil && info.Mode().IsRegular() {
			row.Artifacts = append(row.Artifacts, batchArtifact{i, label})
		}
	}
	return row
}

func openArtifact(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, os.ErrNotExist
	}
	file, err := root.Open(name)
	return file, info, err
}

func batchURL(status model.OrderStatus, page int, id int64, kind int) string {
	query := make(url.Values)
	if status != "" {
		query.Set("status", string(status))
	}
	if page > 1 {
		query.Set("page", strconv.Itoa(page))
	}
	if id > 0 {
		query.Set("id", strconv.FormatInt(id, 10))
	}
	if kind >= 0 {
		query.Set("kind", strconv.Itoa(kind))
	}
	if len(query) == 0 {
		return "/"
	}
	path := "/?" + query.Encode()
	if id > 0 {
		path += "#batch-detail-title"
	}
	return path
}
