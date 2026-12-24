package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
	"nihon-no-hikari-api/internal/auth"
	"nihon-no-hikari-api/internal/user"
)

const keyringService = "gakkobit-mcp"

var errLogin = errors.New("sesi tidak tersedia atau berubah; jalankan gakkobit-mcp login di terminal")

type transportError struct{ message string }

func (e *transportError) Error() string { return e.message }

type vault interface {
	Get(string, string) (string, error)
	Set(string, string, string) error
	Delete(string, string) error
}
type systemVault struct{}

func (systemVault) Get(s, u string) (string, error) { return keyring.Get(s, u) }
func (systemVault) Set(s, u, v string) error        { return keyring.Set(s, u, v) }
func (systemVault) Delete(s, u string) error        { return keyring.Delete(s, u) }

type apiClient struct {
	origin string
	http   *http.Client
	vault  vault
	mu     sync.Mutex
}

func parseOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || u.Opaque != "" {
		return "", errors.New("API URL harus berupa origin tanpa path, kredensial, query, atau fragmen")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", errors.New("API URL harus HTTPS atau HTTP loopback")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", errors.New("host API tidak valid")
	}
	ip := net.ParseIP(host)
	if u.Scheme == "http" && host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", errors.New("HTTP hanya diizinkan untuk loopback")
	}
	if ip != nil {
		host = ip.String()
	}
	port := u.Port()
	if port == "80" && u.Scheme == "http" || port == "443" && u.Scheme == "https" {
		port = ""
	}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	u.Path = ""
	return u.String(), nil
}
func newClient(origin string, v vault) *apiClient {
	return &apiClient{origin: origin, vault: v, http: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *apiClient) raw(ctx context.Context, method, path string, body []byte, token string, headers http.Header) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.origin+"/api/v1"+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, values := range headers {
		for _, v := range values {
			req.Header.Add(k, v)
		}
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, &transportError{message: "API tidak dapat dihubungi di " + c.origin}
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return res.StatusCode, res.Header, nil, &transportError{message: "respons API tidak dapat dibaca"}
	}
	return res.StatusCode, res.Header, b, nil
}
func (c *apiClient) loadStored() (auth.AuthSession, error) {
	var s auth.AuthSession
	raw, err := c.vault.Get(keyringService, c.origin)
	if err != nil || json.Unmarshal([]byte(raw), &s) != nil || s.ID == uuid.Nil || s.AccessToken == "" || s.RefreshToken == "" {
		return s, errLogin
	}
	return s, nil
}
func (c *apiClient) load() (auth.AuthSession, error) {
	s, err := c.loadStored()
	if err != nil || !time.Now().Before(s.RefreshTokenExpiresAt) {
		return s, errLogin
	}
	return s, nil
}
func (c *apiClient) store(s auth.AuthSession) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(b) > 2560 {
		return errors.New("sesi terlalu besar untuk Credential Manager")
	}
	if err = c.vault.Set(keyringService, c.origin, string(b)); err != nil {
		return errors.New("gagal menyimpan sesi di Credential Manager")
	}
	return nil
}
func (c *apiClient) revoke(ctx context.Context, s auth.AuthSession) error {
	if s.ID == uuid.Nil {
		return nil
	}
	b, _ := json.Marshal(auth.LogoutRequest{ID: s.ID.String()})
	status, _, data, err := c.raw(ctx, "POST", "/auth/signout", b, s.AccessToken, nil)
	var r struct {
		Success bool `json:"success"`
	}
	if err != nil || status < 200 || status >= 300 || json.Unmarshal(data, &r) != nil || !r.Success {
		return errors.New("pencabutan sesi jarak jauh gagal")
	}
	return nil
}
func (c *apiClient) login(ctx context.Context, email, password string) error {
	b, _ := json.Marshal(auth.SignInRequest{Email: email, Password: password})
	status, _, data, err := c.raw(ctx, "POST", "/auth/signin", b, "", nil)
	var r auth.SignInResponse
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 || json.Unmarshal(data, &r) != nil || !r.Success {
		return errors.New("login gagal")
	}
	s := r.Data.Session
	fail := func(e error) error {
		if c.revoke(ctx, s) != nil {
			return fmt.Errorf("%s; pencabutan sesi baru gagal", e)
		}
		return e
	}
	if r.Data.Role != user.RoleAdmin || s.ID == uuid.Nil || s.AccessToken == "" || s.RefreshToken == "" {
		return fail(errors.New("akun bukan admin atau sesi tidak valid"))
	}
	status, _, data, err = c.raw(ctx, "GET", "/admin/me", nil, s.AccessToken, nil)
	var me auth.MeResponse
	if err != nil || status < 200 || status >= 300 || json.Unmarshal(data, &me) != nil || !me.Success || me.Role != string(user.RoleAdmin) {
		return fail(errors.New("verifikasi admin gagal"))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err = c.store(s); err != nil {
		return fail(err)
	}
	return nil
}
func (c *apiClient) logout(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, err := c.loadStored()
	if err != nil {
		return err
	}
	remote := c.revoke(ctx, s)
	local := c.vault.Delete(keyringService, c.origin)
	if local != nil {
		return errors.New("gagal menghapus sesi lokal")
	}
	return remote
}
func (c *apiClient) refresh(ctx context.Context, s auth.AuthSession) (auth.AuthSession, error) {
	b, _ := json.Marshal(auth.TokenRequest{GrantType: "refresh", Token: s.RefreshToken})
	status, _, data, err := c.raw(ctx, "POST", "/auth/token", b, "", nil)
	var r auth.RefreshTokenResponse
	if err != nil || status < 200 || status >= 300 || json.Unmarshal(data, &r) != nil || !r.Success || r.Data.ID != s.ID || r.Data.AccessToken == "" || r.Data.RefreshToken == "" {
		return s, errLogin
	}
	current, err := c.load()
	if err != nil || current.ID != s.ID || current.RefreshToken != s.RefreshToken {
		return s, errLogin
	}
	if r.Data.RefreshTokenExpiresAt.After(s.RefreshTokenExpiresAt) {
		r.Data.RefreshTokenExpiresAt = s.RefreshTokenExpiresAt
	}
	if err = c.store(r.Data); err != nil {
		return s, err
	}
	return r.Data, nil
}

// request holds the session lock across refresh and execution, and checks the vault on every call.
func (c *apiClient) request(ctx context.Context, method, path string, body []byte, headers http.Header, bound uuid.UUID) (int, http.Header, []byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, err := c.load()
	if err != nil || (bound != uuid.Nil && bound != s.ID) {
		return 0, nil, nil, errLogin
	}
	refreshed := false
	if time.Until(s.AccessTokenExpiresAt) <= 15*time.Second {
		s, err = c.refresh(ctx, s)
		if err != nil {
			return 0, nil, nil, err
		}
		refreshed = true
	}
	status, h, data, err := c.raw(ctx, method, path, body, s.AccessToken, headers)
	if err != nil || status != http.StatusUnauthorized || refreshed {
		return status, h, data, err
	}
	current, err := c.load()
	if err != nil || current.ID != s.ID || current.RefreshToken != s.RefreshToken {
		return 0, nil, nil, errLogin
	}
	s, err = c.refresh(ctx, s)
	if err != nil {
		return 0, nil, nil, err
	}
	return c.raw(ctx, method, path, body, s.AccessToken, headers)
}
