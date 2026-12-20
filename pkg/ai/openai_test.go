package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOpenAIResponsesUsesStrictSchemaAndReportsUsage(t *testing.T) {
	provider := OpenAI{Key: "test", Model: "fixture"}
	provider.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var payload struct {
			Store *bool `json:"store"`
			Text  struct {
				Format struct {
					Strict bool   `json:"strict"`
					Type   string `json:"type"`
				} `json:"format"`
			} `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer test" ||
			payload.Store == nil || *payload.Store || !payload.Text.Format.Strict || payload.Text.Format.Type != "json_schema" {
			t.Fatalf("unexpected request: %s %#v", r.URL, payload)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{
			"status":"completed","usage":{"input_tokens":7,"output_tokens":4},
			"output":[{"type":"message","content":[{"type":"output_text","text":"{\"item\":\"ok\"}"}]}]
		}`))}, nil
	})}
	raw, usage, err := provider.Generate(context.Background(), Prompt{
		Name: "test_v1", Input: json.RawMessage(`{"topic":"test"}`),
		Schema: Object(map[string]Schema{"item": String()}), MaxOutputTokens: 100,
	})
	if err != nil || string(raw) != `{"item":"ok"}` || usage != (Usage{7, 4}) {
		t.Fatalf("raw = %s, usage = %#v, error = %v", raw, usage, err)
	}
}
