package question

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

func TestDraftRevisionHandlerContract(t *testing.T) {
	lesson, id := uuid.New(), uuid.New()
	input := validReadingSet(lesson)
	live, _ := json.Marshal(input)
	var draft json.RawMessage
	state := QuestionSetState{Kind: input.Kind, Skill: &input.Skill, LessonID: input.LessonID}
	repo := &contentRepositoryStub{
		content: func(context.Context, string, uuid.UUID) (json.RawMessage, error) { return live, nil },
		draft: func(context.Context, string, uuid.UUID) (json.RawMessage, error) {
			if draft == nil {
				return nil, ErrNotFound
			}
			return draft, nil
		},
		setState: func(context.Context, uuid.UUID) (QuestionSetState, error) { return state, nil },
		saveDraft: func(_ context.Context, _ string, _ uuid.UUID, raw json.RawMessage) error {
			draft = raw
			return nil
		},
	}
	h := &Handler{service: newStubService(repo)}
	app := fiber.New()
	app.Get("/question-sets/:id", h.adminDetail)
	app.Patch("/question-sets/:id", h.adminUpdate)
	path := "/question-sets/" + id.String()
	const revision = "X-Gakkobit-Draft-Revision"
	get := func(want string) {
		t.Helper()
		res, err := app.Test(httptest.NewRequest("GET", path, nil))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != 200 || res.Header.Get(revision) != want {
			t.Fatalf("GET: status=%d revision=%q; want 200/%q", res.StatusCode, res.Header.Get(revision), want)
		}
	}
	patch := func(header, title string, wantStatus int) {
		t.Helper()
		input.Title = title
		raw, _ := json.Marshal(input)
		req := httptest.NewRequest("PATCH", path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		if header != "" {
			req.Header.Set(revision, header)
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != wantStatus {
			t.Fatalf("PATCH %q: got %d; want %d", title, res.StatusCode, wantStatus)
		}
		if wantStatus == 409 {
			var result struct {
				Success bool   `json:"success"`
				Error   string `json:"error"`
			}
			if err := json.NewDecoder(res.Body).Decode(&result); err != nil || result.Success || result.Error != "Draf berubah atau tidak lagi dapat diedit. Tinjau ulang." {
				t.Fatalf("wrong conflict response: %+v %v", result, err)
			}
		}
	}

	get("none")
	// The hash must include the persisted bytes, including whitespace stripped on response serialization.
	draft = json.RawMessage(`{ "title": "concurrent editor" }`)
	prior := fmt.Sprintf("%x", sha256.Sum256(draft))
	get(prior)
	patch("none", "must not write", 409)
	get(prior)

	patch(prior, "new draft", 200)
	next := fmt.Sprintf("%x", sha256.Sum256(draft))
	get(next)
	patch(prior, "stale draft", 409)
	get(next)

	state.Published = true
	patch(next, "set already published", 409)
	get(next)
	patch("", "ordinary editor update after publish", 200)
	var stored SetInput
	if err := json.Unmarshal(draft, &stored); err != nil || stored.Title != "ordinary editor update after publish" {
		t.Fatalf("legacy update did not persist: %+v %v", stored, err)
	}
}

func TestHandlerInputContracts(t *testing.T) {
	h := &Handler{service: NewService(nil, nil)}
	app := fiber.New()
	app.Post("/question-sets", h.adminCreate)
	app.Get("/question-sets/:id", h.adminDetail)
	app.Patch("/question-sets/:id", h.adminUpdate)
	app.Post("/question-sets/:id/publish", h.adminPublish)
	app.Delete("/question-sets/:id", h.adminRemove)
	app.Post("/question-sets/:id/restore", h.adminRestore)
	app.Post("/templates/preview", h.previewTemplate)
	for _, tc := range []struct{ method, path, body, message string }{
		{"GET", "/question-sets/bad", "", "ID tidak valid"},
		{"PATCH", "/question-sets/bad", `{}`, "ID tidak valid"},
		{"POST", "/question-sets/bad/publish", "", "ID tidak valid"},
		{"DELETE", "/question-sets/bad", "", "ID tidak valid"},
		{"POST", "/question-sets/bad/restore", "", "ID tidak valid"},
		{"POST", "/question-sets", `[]`, "json: cannot unmarshal array into Go value of type admin.setInput"},
		{"POST", "/question-sets", `{"passing_score":"bad"}`, "json: cannot unmarshal string into Go struct field setInput.passing_score of type int16"},
		{"POST", "/question-sets", `{}`, "jenis set tidak valid"},
		{"POST", "/templates/preview", `{"unknown":true}`, "payload template tidak valid"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			var body map[string]any
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != 400 || len(body) != 2 || body["success"] != false || body["error"] != tc.message {
				t.Fatalf("status=%d body=%v; want 400/%q", res.StatusCode, body, tc.message)
			}
		})
	}
}
