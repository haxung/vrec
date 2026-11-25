package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	check(send("GET", "/auth/session", alice, "", ""), http.StatusUnauthorized)
	login("alice", original, http.StatusUnauthorized)
	alice = login("alice", "test-password-new", http.StatusNoContent)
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
	check(send("POST", "/auth/logout", alice, "", ""), http.StatusNoContent)
	check(send("GET", "/auth/session", alice, "", ""), http.StatusUnauthorized)
}
