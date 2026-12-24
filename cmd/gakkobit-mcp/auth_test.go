package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"nihon-no-hikari-api/internal/auth"
	"nihon-no-hikari-api/internal/user"
)

type failedVault struct{}

func (failedVault) Get(string, string) (string, error) { return "", errors.New("failed") }
func (failedVault) Set(string, string, string) error   { return errors.New("failed") }
func (failedVault) Delete(string, string) error        { return errors.New("failed") }
func TestLoginVaultFailureRevokesSession(t *testing.T) {
	id := uuid.New()
	var revoked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/signin":
			json.NewEncoder(w).Encode(auth.SignInResponse{Success: true, Data: auth.SignInData{Role: user.RoleAdmin, Session: auth.AuthSession{ID: id, AccessToken: "fake-access", RefreshToken: "fake-refresh", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshTokenExpiresAt: time.Now().Add(time.Hour)}}})
		case "/api/v1/admin/me":
			fmt.Fprint(w, `{"success":true,"role":"Admin"}`)
		case "/api/v1/auth/signout":
			revoked.Add(1)
			fmt.Fprint(w, `{"success":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	err := newClient(server.URL, failedVault{}).login(context.Background(), "test@example.invalid", "fake-password")
	if err == nil || revoked.Load() != 1 {
		t.Fatal("failed vault did not revoke")
	}
	for _, secret := range []string{"fake-access", "fake-refresh", "fake-password"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("secret in error")
		}
	}
}
func TestLogoutRevokesAndRemoves(t *testing.T) {
	var revoked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/signout" {
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		revoked.Add(1)
		fmt.Fprint(w, `{"success":true}`)
	}))
	defer server.Close()
	v := &memoryVault{}
	testSession(t, v)
	c := newClient(server.URL, v)
	if err := c.logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if revoked.Load() != 1 || v.value != "" {
		t.Fatal("logout did not revoke and remove session")
	}
}
func TestSessionReplacementRejectsBoundRequest(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	v := &memoryVault{}
	testSession(t, v)
	c := newClient(server.URL, v)
	original, err := c.load()
	if err != nil {
		t.Fatal(err)
	}
	testSession(t, v)
	_, _, _, err = c.request(context.Background(), "POST", "/admin/readings", []byte(`{}`), nil, original.ID)
	if err == nil || requests.Load() != 0 {
		t.Fatal("request sent under replacement session")
	}
}
func TestForbiddenDoesNotRefresh(t *testing.T) {
	var refreshes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/token" {
			refreshes.Add(1)
		}
		http.Error(w, "forbidden", 403)
	}))
	defer server.Close()
	v := &memoryVault{}
	testSession(t, v)
	status, _, _, err := newClient(server.URL, v).request(context.Background(), "GET", "/admin/me", nil, nil, uuid.Nil)
	if err != nil || status != 403 || refreshes.Load() != 0 {
		t.Fatalf("unexpected result %d %v", status, err)
	}
}
func TestWriteTimeoutIsNotRetried(t *testing.T) {
	var writes atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { writes.Add(1); <-release }))
	defer server.Close()
	v := &memoryVault{}
	testSession(t, v)
	c := newClient(server.URL, v)
	c.http.Timeout = 200 * time.Millisecond
	_, _, _, err := c.request(context.Background(), "POST", "/admin/readings", []byte(`{}`), nil, uuid.Nil)
	close(release)
	var network *transportError
	if !errors.As(err, &network) || writes.Load() != 1 {
		t.Fatalf("write timeout retried or misclassified: %v, writes=%d", err, writes.Load())
	}
}
