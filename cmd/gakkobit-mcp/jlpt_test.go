package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestMCPJLPTStopsAfterFirstFailure(t *testing.T) {
	var posts atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/admin/me":
			fmt.Fprint(w, `{"success":true,"role":"Admin"}`)
		case r.Method == "POST" && r.URL.Path == "/api/v1/admin/jlpt/questions":
			n := posts.Add(1)
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["is_active"] != false {
				t.Error("question was not inactive")
			}
			if n == 1 {
				fmt.Fprint(w, `{"success":true,"data":{"id":"e24e263d-74ae-4704-87b4-8d3bdc1553fc"}}`)
			} else {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"success":false,"field_errors":{"options":"invalid"}}`)
			}
		default:
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	v := &memoryVault{}
	testSession(t, v)
	s := connectTest(t, newClient(api.URL, v))
	questions := []any{}
	for i := range 3 {
		questions = append(questions, map[string]any{"prompt": fmt.Sprintf("よみかたをえらんでください %d", i), "stimulus": "", "slots": map[string]any{"prefix": "", "suffix": "", "star_slot": 0}, "options": []string{"えき", "えい", "えさ", "いき"}, "correct_index": 0, "explanation": "Jawaban pertama.", "script": []any{}, "difficulty": "easy", "difficulty_rationale": "Kosakata dasar."})
	}
	p := outputMap(t, call(t, s, "gakkobit_preview", map[string]any{"feature": "jlpt", "action": "create", "request": map[string]any{"level": "N5", "section": "moji_goi", "mondai_type": "kanji_yomi", "usage": "mock", "topic": "Stasiun", "count": 3}, "destination": map[string]any{}, "candidate": map[string]any{"questions": questions}}))
	result := outputMap(t, call(t, s, "gakkobit_save", map[string]any{"preview_id": p["preview_id"]}))
	if posts.Load() != 2 || fmt.Sprint(result["failed_index"]) != "2" || fmt.Sprint(result["saved_count"]) != "1" || result["outcome_unknown"] != false {
		t.Fatalf("unexpected partial result %v (posts=%d)", result, posts.Load())
	}
	notAttempted, ok := result["not_attempted_indices"].([]any)
	if !ok || len(notAttempted) != 1 || fmt.Sprint(notAttempted[0]) != "3" {
		t.Fatalf("unexpected remaining indices %v", result)
	}
}
