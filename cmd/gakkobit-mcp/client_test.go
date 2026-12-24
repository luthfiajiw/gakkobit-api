package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"nihon-no-hikari-api/internal/auth"
)

func TestOriginRestrictions(t *testing.T) {
	for _, s := range []string{"https://example.org/path", "http://example.org", "https://user:secret@example.org", "https://example.org?q=x", "https://example.org/#x"} {
		if _, err := parseOrigin(s); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	for _, s := range []string{"http://127.0.0.1:8000/", "http://localhost:8000", "https://example.org"} {
		if _, err := parseOrigin(s); err != nil {
			t.Errorf("rejected %s: %v", s, err)
		}
	}
}
func TestConcurrentRefreshPreservesExpiry(t *testing.T) {
	v := &memoryVault{}
	id := uuid.New()
	deadline := time.Now().Add(time.Hour).UTC()
	initial := auth.AuthSession{ID: id, AccessToken: "old-access", RefreshToken: "old-refresh", AccessTokenExpiresAt: time.Now().Add(-time.Second), RefreshTokenExpiresAt: deadline}
	b, _ := json.Marshal(initial)
	v.value = string(b)
	var refreshes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/token":
			refreshes.Add(1)
			json.NewEncoder(w).Encode(auth.RefreshTokenResponse{Success: true, Data: auth.AuthSession{ID: id, AccessToken: "new-access", RefreshToken: "new-refresh", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshTokenExpiresAt: deadline.Add(time.Hour)}})
		case "/api/v1/admin/me":
			if r.Header.Get("Authorization") != "Bearer new-access" {
				http.Error(w, "bad", 401)
				return
			}
			fmt.Fprint(w, `{"success":true,"role":"Admin"}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := newClient(server.URL, v)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, _, _, err := c.request(context.Background(), "GET", "/admin/me", nil, nil, id)
			if err != nil || status != 200 {
				t.Errorf("request: %d %v", status, err)
			}
		}()
	}
	wg.Wait()
	if refreshes.Load() != 1 {
		t.Fatalf("refresh count %d", refreshes.Load())
	}
	s, err := c.load()
	if err != nil || !s.RefreshTokenExpiresAt.Equal(deadline) {
		t.Fatalf("expiry changed: %v %v", s.RefreshTokenExpiresAt, err)
	}
}
func TestRedirectDoesNotForwardAuthorization(t *testing.T) {
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Store(true) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	v := &memoryVault{}
	testSession(t, v)
	status, _, _, err := newClient(server.URL, v).request(context.Background(), "GET", "/admin/me", nil, nil, uuid.Nil)
	if err != nil || status != http.StatusTemporaryRedirect || leaked.Load() {
		t.Fatalf("redirect followed: status=%d err=%v", status, err)
	}
}
func TestLookupProjection(t *testing.T) {
	input := map[string]any{"id": "x", "token_overrides": []any{map[string]any{"token": 1, "reading": "がく", "unknown": "secret"}}, "tokens": []any{"学", "校"}, "future_private_field": "secret", "media_url": "https://invalid"}
	b, _ := json.Marshal(project(input))
	s := string(b)
	if !strings.Contains(s, `"token_overrides"`) || !strings.Contains(s, `"tokens"`) || strings.Contains(s, "secret") || strings.Contains(s, "media_url") {
		t.Fatalf("unexpected projection %s", s)
	}
}
