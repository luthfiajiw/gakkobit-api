package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestMCPQuestionAppendUsesRevision(t *testing.T) {
	const id = "e24e263d-74ae-4704-87b4-8d3bdc1553fc"
	const lesson = "f24e263d-74ae-4704-87b4-8d3bdc1553fc"
	var writes atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/admin/me":
			fmt.Fprint(w, `{"success":true,"role":"Admin"}`)
		case r.Method == "GET" && r.URL.Path == "/api/v1/admin/question-sets/"+id:
			w.Header().Set("X-Gakkobit-Draft-Revision", "none")
			fmt.Fprintf(w, `{"success":true,"data":{"id":%q,"version":1,"archived_at":null,"is_published":false,"kind":"practice","lesson_id":%q,"module_id":null,"skill":"reading","title":"Test","passing_score":50,"order_index":1,"questions":[{"question_type":"multiple_choice","prompt_text":"old","stimulus_text":"old text","points":1,"options":[{"label":"a","is_correct":true},{"label":"b","is_correct":false}]}]},"draft":null}`, id, lesson)
		case r.Method == "PATCH" && r.URL.Path == "/api/v1/admin/question-sets/"+id:
			writes.Add(1)
			if r.Header.Get("X-Gakkobit-Draft-Revision") != "none" {
				t.Error("missing precondition")
			}
			var body struct {
				Questions []json.RawMessage `json:"questions"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Questions) != 2 {
				t.Error("append lost old question")
			}
			fmt.Fprint(w, `{"success":true,"draft":true}`)
		default:
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	v := &memoryVault{}
	testSession(t, v)
	s := connectTest(t, newClient(api.URL, v))
	p := outputMap(t, call(t, s, "gakkobit_preview", map[string]any{"feature": "question", "action": "append", "target_id": id, "request": map[string]any{"source_type": "topic", "topic": "Stasiun", "level": "N5", "count": 1, "option_count": 2, "instruction_language": "id"}, "destination": map[string]any{}, "candidate": map[string]any{"questions": []any{map[string]any{"prompt_text": "Baru", "stimulus_text": "駅", "options": []string{"eki", "gakkou"}, "correct_index": 0, "explanation": ""}}}}))
	result := outputMap(t, call(t, s, "gakkobit_save", map[string]any{"preview_id": p["preview_id"]}))
	if result["status"] != "draft" || writes.Load() != 1 {
		t.Fatalf("unexpected save: %v", result)
	}
}
