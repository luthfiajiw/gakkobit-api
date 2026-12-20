package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestGeminiRequestsStructuredOutputAndCountsThinkingTokens(t *testing.T) {
	provider := Gemini{Key: "test", Model: "gemini-3.1-flash-lite"}
	provider.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Host != "generativelanguage.googleapis.com" ||
			r.URL.Path != "/v1beta/models/gemini-3.1-flash-lite:generateContent" ||
			r.URL.RawQuery != "" || r.Header.Get("x-goog-api-key") != "test" ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("unexpected Gemini endpoint or headers")
		}
		var input struct {
			SystemInstruction geminiContent   `json:"systemInstruction"`
			Contents          []geminiContent `json:"contents"`
			GenerationConfig  struct {
				MIME     string `json:"responseMimeType"`
				Schema   Schema `json:"responseJsonSchema"`
				MaxToken int    `json:"maxOutputTokens"`
			} `json:"generationConfig"`
			Store *bool `json:"store"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if len(input.SystemInstruction.Parts) != 1 || input.SystemInstruction.Parts[0].Text != "system" ||
			len(input.Contents) != 1 || input.Contents[0].Role != "user" || len(input.Contents[0].Parts) != 1 ||
			input.Contents[0].Parts[0].Text != `{"topic":"日本語"}` ||
			input.GenerationConfig.MIME != "application/json" || input.GenerationConfig.Schema["type"] != "object" ||
			input.GenerationConfig.Schema["additionalProperties"] != false || input.GenerationConfig.MaxToken != 100 ||
			input.Store == nil || *input.Store {
			t.Fatalf("unexpected payload: %#v", input)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{
			"candidates":[{"finishReason":"STOP","content":{"parts":[
				{"text":"internal thought","thought":true},{"text":"{\"item\":"},{"text":"\"日本語\"}"}
			]}}],
			"usageMetadata":{"promptTokenCount":7,"candidatesTokenCount":4,"thoughtsTokenCount":5}
		}`))}, nil
	})}
	raw, usage, err := provider.Generate(context.Background(), Prompt{
		Instructions: "system", Input: json.RawMessage(`{"topic":"日本語"}`),
		Schema: Object(map[string]Schema{"item": String()}), MaxOutputTokens: 100,
	})
	if err != nil || string(raw) != `{"item":"日本語"}` || usage != (Usage{InputTokens: 7, OutputTokens: 9}) {
		t.Fatalf("raw = %s, usage = %#v, error = %v", raw, usage, err)
	}
}

func TestGeminiClassifiesProviderFailures(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"busy", 503, `{"error":{"message":"details"}}`, ErrUnavailable},
		{"bad key", 403, `{"error":{"message":"details"}}`, ErrProvider},
		{"blocked prompt", 200, `{"promptFeedback":{"blockReason":"SAFETY"}}`, ErrProvider},
		{"blocked candidate", 200, `{"candidates":[{"finishReason":"SAFETY"}]}`, ErrProvider},
		{"truncated candidate", 200, `{"candidates":[{"finishReason":"MAX_TOKENS","content":{"parts":[{"text":"{}"}]}}]}`, ErrInvalidOutput},
		{"invalid JSON", 200, `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"not JSON"}]}}]}`, ErrInvalidOutput},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := Gemini{Model: "gemini-3.1-flash-lite", Client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})}}
			data, _, err := provider.Generate(context.Background(), Prompt{})
			if data != nil || !errors.Is(err, test.want) {
				t.Fatalf("data=%s, error=%v; want %v", data, err, test.want)
			}
		})
	}
}

func TestGeminiQuotaRejectionDoesNotRetryOrChargeBudget(t *testing.T) {
	ledger := &ledgerStub{maxCalls: 2}
	calls := 0
	provider := Gemini{Model: "gemini-3.1-flash-lite", Client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"quota"}}`))}, nil
	})}}
	engine := &Engine{Provider: provider, Log: ledger, Timeout: time.Second, Retries: 1, Budget: 1, InputPrice: 1, OutputPrice: 2}
	_, _, err := Generate(context.Background(), engine, uuid.New(), "question", "generate", struct{}{},
		Prompt{Name: "test_v1", MaxOutputTokens: 100}, 1, func(*struct{}) (int, int) {
			t.Fatal("quota rejection must not enter validation")
			return 0, 0
		})
	if !errors.Is(err, ErrRateLimit) || calls != 1 || len(ledger.reservations) != 1 ||
		ledger.reservations[0].Reserved <= 0 || len(ledger.costs) != 1 || ledger.costs[0] != 0 ||
		ledger.statuses[0] != "failed" {
		t.Fatalf("calls=%d, ledger=%#v, err=%v", calls, ledger, err)
	}
}
