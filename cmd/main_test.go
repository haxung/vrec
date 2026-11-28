package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"vrec/internal/account"
	"vrec/internal/config"
	"vrec/internal/handler"
	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/internal/service"
	"vrec/internal/web"
)

func TestPrivateWorkspace(t *testing.T) {
	db, err := repository.NewDB(&config.DBConfig{Path: filepath.Join(t.TempDir(), "vrec.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := account.NewStore(db)
	orders := repository.NewOrderRepository(db)
	log := zap.NewNop()
	orderService := service.NewOrderService(orders, nil, log)
	orderHandler := handler.NewOrderHandler(orderService, nil, nil, nil, nil, nil, log)
	router := setupRouter(log, orderHandler, web.New(store, orders, log, true))

	send := func(method, path string, cookie *http.Cookie, origin, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	check := func(res *httptest.ResponseRecorder, want int) {
		t.Helper()
		if res.Code != want {
			t.Fatalf("HTTP %d; want %d (%s)", res.Code, want, res.Body.String())
		}
	}
	const original = "test-password-one"
	login := func(username, password string, want int) *http.Cookie {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"username": username, "password": password})
		res := send("POST", "/auth/login", nil, "https://example.test", string(body))
		check(res, want)
		if want != http.StatusNoContent {
			return nil
		}
		cookies := res.Result().Cookies()
		if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode {
			t.Fatalf("unexpected cookie attributes")
		}
		return cookies[0]
	}

	check(send("GET", "/", nil, "", ""), http.StatusOK)
	check(send("GET", "/orders", nil, "", ""), http.StatusUnauthorized)
	check(send("POST", "/auth/register", nil, "", "{}"), http.StatusNotFound)
	for _, name := range []string{"alice", "bob"} {
		if err := store.Create(t.Context(), name, []byte(original)); err != nil {
			t.Fatal(err)
		}
	}
	alice := login("alice", original, http.StatusNoContent)
	bob := login("bob", original, http.StatusNoContent)
	owner, err := store.Session(t.Context(), alice.Value)
	if err != nil {
		t.Fatal(err)
	}
	order := &model.Order{OwnerID: &owner.ID, OrderNo: uuid.New(), Status: model.OrderStatusProcessing}
	if err := orders.Create(t.Context(), order); err != nil {
		t.Fatal(err)
	}
	id := order.OrderNo.String()
	check(send("GET", "/orders/"+id, alice, "", ""), http.StatusOK)
	for _, path := range []string{"/orders/", "/results/", "/subtitles/", "/meeting_notes/"} {
		check(send("GET", path+id, bob, "", ""), http.StatusNotFound)
	}
	check(send("DELETE", "/orders/"+id, bob, "", ""), http.StatusNotFound)
	check(send("POST", "/meeting_notes/"+id, bob, "", ""), http.StatusNotFound)
	list := send("GET", "/orders?limit=20", bob, "", "")
	check(list, http.StatusOK)
	if strings.Contains(list.Body.String(), id) {
		t.Fatal("another account's order appeared in the list")
	}
	check(send("POST", "/auth/logout", alice, "https://other.test", ""), http.StatusForbidden)
	check(send("GET", "/auth/session", alice, "", ""), http.StatusOK)
	if err := store.ResetPassword(t.Context(), "alice", []byte("test-password-new")); err != nil {
		t.Fatal(err)
	}
	staleSession := send("GET", "/auth/session", alice, "", "")
	check(staleSession, http.StatusUnauthorized)
	expired := staleSession.Result().Cookies()
	if len(expired) != 1 || expired[0].Name != alice.Name || expired[0].Path != alice.Path ||
		expired[0].Value != "" || expired[0].MaxAge >= 0 || !expired[0].HttpOnly || !expired[0].Secure {
		t.Fatalf("session probe did not expire the stale cookie: %v", expired)
	}
	if staleSession.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("stale session response must not be cached")
	}
	login("alice", original, http.StatusUnauthorized)
	alice = login("alice", "test-password-new", http.StatusNoContent)
	check(send("GET", "/auth/session", alice, "", ""), http.StatusOK)
	userAfterReset, err := store.Session(t.Context(), alice.Value)
	if err != nil || userAfterReset.ID != owner.ID {
		t.Fatalf("password reset changed account identity: %v, %v", userAfterReset, err)
	}
	list = send("GET", "/orders?limit=20", alice, "", "")
	check(list, http.StatusOK)
	if !strings.Contains(list.Body.String(), id) {
		t.Fatal("order missing from the owner's list after password reset")
	}
	check(send("GET", "/orders/"+id, alice, "", ""), http.StatusOK)
	check(send("GET", "/orders/"+id, bob, "", ""), http.StatusNotFound)
	finished := &model.Order{
		OwnerID: &owner.ID, OrderNo: uuid.New(), Status: model.OrderStatusSuccess,
		OriginalURL: "https://storage.example/vrec/" + url.PathEscape("周会复盘") + "-" + uuid.NewString() + ".wav",
		S3Key:       "vrec/audio/test.wav",
	}
	if err := orders.Create(t.Context(), finished); err != nil {
		t.Fatal(err)
	}
	result := &model.TranscriptionResult{OrderNo: finished.OrderNo, ResultText: "example"}
	results := repository.NewTranscriptionResultRepository(db)
	if err := results.Create(t.Context(), result); err != nil {
		t.Fatal(err)
	}
	readPage := func(query string, cookie *http.Cookie) repository.OrderPage {
		t.Helper()
		res := send("GET", "/orders?"+query, cookie, "", "")
		check(res, http.StatusOK)
		var payload struct {
			Code int                  `json:"code"`
			Data repository.OrderPage `json:"data"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || payload.Code != 0 {
			t.Fatalf("load order page: %s (%v)", res.Body, err)
		}
		return payload.Data
	}
	page := readPage("limit=1&page=2", alice)
	if page.Page != 2 || page.TotalPages != 2 || page.Total != 2 || len(page.Orders) != 1 {
		t.Fatalf("unexpected second page: %+v", page)
	}
	for _, term := range []string{"周会", strings.ToUpper(finished.OrderNo.String()[:12])} {
		page = readPage("page=1&q="+url.QueryEscape(term), alice)
		if page.Total != 1 || len(page.Orders) != 1 || page.Orders[0].OrderNo != finished.OrderNo {
			t.Fatalf("search %q returned %+v", term, page)
		}
		if page := readPage("page=1&q="+url.QueryEscape(term), bob); page.Total != 0 {
			t.Fatalf("search %q disclosed another account's record", term)
		}
	}
	subtitlePath := "/subtitles/" + finished.OrderNo.String()
	check(send("POST", subtitlePath, bob, "", ""), http.StatusNotFound)
	check(send("POST", subtitlePath, alice, "", ""), http.StatusAccepted)
	check(send("POST", subtitlePath, alice, "", ""), http.StatusAccepted)
	queuedSubtitle := send("GET", subtitlePath, alice, "", "")
	check(queuedSubtitle, http.StatusOK)
	if !strings.Contains(queuedSubtitle.Body.String(), `"status":"queued"`) {
		t.Fatalf("queued subtitle unavailable on GET: %s", queuedSubtitle.Body)
	}
	path := "/orders/" + finished.OrderNo.String() + "/record"
	check(send("DELETE", path, bob, "", ""), http.StatusNotFound)
	check(send("DELETE", path, alice, "https://other.test", ""), http.StatusForbidden)
	check(send("DELETE", path, alice, "", ""), http.StatusNoContent)
	check(send("GET", "/orders/"+finished.OrderNo.String(), alice, "", ""), http.StatusNotFound)
	check(send("GET", "/results/"+finished.OrderNo.String(), alice, "", ""), http.StatusNotFound)
	if result, err := results.GetByOrderNo(t.Context(), finished.OrderNo); err != nil || result == nil || result.ResultText != "example" {
		t.Fatalf("result after delete: %v, %v", result, err)
	}
	var key string
	if err := db.QueryRowContext(t.Context(), "SELECT s3_key FROM orders WHERE order_no = ? AND deleted_at IS NOT NULL",
		finished.OrderNo).Scan(&key); err != nil || key != finished.S3Key {
		t.Fatalf("soft-deleted order lost its S3 key: %q, %v", key, err)
	}
	if page := readPage("page=1&q="+url.QueryEscape("周会"), alice); page.Total != 0 {
		t.Fatalf("soft-deleted order appeared in search: %+v", page)
	}
	page = readPage("limit=1&page=2", alice)
	if page.Page != 1 || page.Total != 1 {
		t.Fatalf("page did not adjust after delete: %+v", page)
	}
	pendingDelete := send("DELETE", "/orders/"+id+"/record", alice, "", "")
	if !strings.Contains(pendingDelete.Body.String(), "任务仍在进行") {
		t.Fatalf("active order was not protected: %s", pendingDelete.Body)
	}
	check(send("POST", "/auth/logout", alice, "", ""), http.StatusNoContent)
	check(send("GET", "/auth/session", alice, "", ""), http.StatusUnauthorized)
}
