package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"nihon-no-hikari-api/internal/auth"
)

type memoryVault struct {
	mu    sync.Mutex
	value string
}

func (v *memoryVault) Get(_, _ string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.value == "" {
		return "", fmt.Errorf("missing")
	}
	return v.value, nil
}
func (v *memoryVault) Set(_, _, s string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.value = s
	return nil
}
func (v *memoryVault) Delete(_, _ string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.value = ""
	return nil
}
func testSession(t *testing.T, v *memoryVault) {
	t.Helper()
	b, err := json.Marshal(auth.AuthSession{ID: uuid.New(), AccessToken: "test-access", RefreshToken: "test-refresh", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshTokenExpiresAt: time.Now().Add(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	v.value = string(b)
}
func connectTest(t *testing.T, c *apiClient) *mcp.ClientSession {
	t.Helper()
	server, err := newServer(c)
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}
func call(t *testing.T, s *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	r, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func outputMap(t *testing.T, r *mcp.CallToolResult) map[string]any {
	t.Helper()
	if r.IsError {
		t.Fatalf("tool failed: %v", r.Content)
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err = json.Unmarshal(b, &out); err != nil || out == nil {
		t.Fatalf("invalid output %s", b)
	}
	return out
}
func TestMCPReadingPreviewAndSave(t *testing.T) {
	var mu sync.Mutex
	posts := 0
	var saved map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/ai/") || strings.Contains(r.URL.Path, "publish") || strings.Contains(r.URL.Path, "render") {
			t.Errorf("forbidden route %s", r.URL.Path)
			http.Error(w, "forbidden", 500)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-access" {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/admin/me":
			fmt.Fprint(w, `{"success":true,"role":"Admin"}`)
		case r.Method == "GET" && r.URL.Path == "/api/v1/admin/readings":
			fmt.Fprint(w, `{"success":true,"data":[],"meta":{}}`)
		case r.Method == "POST" && r.URL.Path == "/api/v1/admin/readings":
			mu.Lock()
			defer mu.Unlock()
			posts++
			if err := json.NewDecoder(r.Body).Decode(&saved); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{"success":true,"data":{"id":"e24e263d-74ae-4704-87b4-8d3bdc1553fc"}}`)
		default:
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	v := &memoryVault{}
	testSession(t, v)
	session := connectTest(t, newClient(api.URL, v))
	outputMap(t, call(t, session, "gakkobit_guide", map[string]any{"feature": "reading"}))
	outputMap(t, call(t, session, "gakkobit_lookup", map[string]any{"resource": "reading"}))
	preview := func(hour string) map[string]any {
		return map[string]any{"feature": "reading", "action": "create", "request": map[string]any{"mode": "full", "level": "N5", "topic": "Janji", "paragraph_count": 1, "question_count": 1, "option_count": 2, "include_translation": true, "include_explanation": true}, "destination": map[string]any{"order_index": 1}, "candidate": map[string]any{"title": "駅で会います", "paragraphs": []any{map[string]any{"japanese": hour + "に駅で会います。", "indonesian": "Kami bertemu di stasiun."}}, "questions": []any{map[string]any{"prompt_text": "何時ですか。", "options": []string{hour, "十時"}, "correct_index": 0, "explanation": "Waktu disebutkan di bacaan.", "evidence": hour + "に駅で会います。"}}}}
	}
	old := outputMap(t, call(t, session, "gakkobit_preview", preview("八時")))["preview_id"].(string)
	if !call(t, session, "gakkobit_preview", map[string]any{"feature": 7}).IsError {
		t.Fatal("malformed replacement accepted")
	}
	if !call(t, session, "gakkobit_save", map[string]any{"preview_id": old}).IsError {
		t.Fatal("old preview survived invalid replacement")
	}
	latest := outputMap(t, call(t, session, "gakkobit_preview", preview("九時")))["preview_id"].(string)
	mu.Lock()
	if posts != 0 {
		t.Fatal("preview wrote content")
	}
	mu.Unlock()
	results := make(chan *mcp.CallToolResult, 2)
	for range 2 {
		go func() {
			r, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "gakkobit_save", Arguments: map[string]any{"preview_id": latest}})
			if err != nil {
				t.Error(err)
			}
			results <- r
		}()
	}
	success := 0
	for range 2 {
		r := <-results
		if r != nil && !r.IsError {
			out := outputMap(t, r)
			if out["status"] != "draft" {
				t.Fatalf("unexpected status %v", out)
			}
			success++
		}
	}
	if success != 1 {
		t.Fatalf("expected one successful save, got %d", success)
	}
	if !call(t, session, "gakkobit_save", map[string]any{"preview_id": latest}).IsError {
		t.Fatal("replay accepted")
	}
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || saved["body_raw"] != "九時に駅で会います。" || saved["is_published"] != false {
		t.Fatalf("incorrect saved draft: %v", saved)
	}
}
func TestMCPStdioHelper(t *testing.T) {
	if os.Getenv("GAKKOBIT_MCP_HELPER") != "1" {
		return
	}
	if err := serve(context.Background(), newClient("http://127.0.0.1:8000", &memoryVault{})); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}
func TestMCPStdioGuideWithoutLogin(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestMCPStdioHelper$")
	cmd.Env = append(os.Environ(), "GAKKOBIT_MCP_HELPER=1")
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := client.Connect(context.Background(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	outputMap(t, call(t, s, "gakkobit_guide", map[string]any{"feature": "reading"}))
}
