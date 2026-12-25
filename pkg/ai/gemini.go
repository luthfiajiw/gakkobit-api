package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type Gemini struct {
	Key, Model string
	Client     *http.Client
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text    string `json:"text"`
	Thought bool   `json:"thought,omitempty"`
}

type geminiResponse struct {
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	Candidates []struct {
		Content      geminiContent `json:"content"`
		FinishReason string        `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokens    int `json:"promptTokenCount"`
		CandidateTokens int `json:"candidatesTokenCount"`
		ThoughtTokens   int `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
}

func (p Gemini) Generate(ctx context.Context, prompt Prompt) (json.RawMessage, Usage, error) {
	body, err := json.Marshal(map[string]any{
		"systemInstruction": geminiContent{Parts: []geminiPart{{Text: prompt.Instructions}}},
		"contents":          []geminiContent{{Role: "user", Parts: []geminiPart{{Text: string(prompt.Input)}}}},
		"generationConfig": map[string]any{
			"responseMimeType":   "application/json",
			"responseJsonSchema": prompt.Schema,
			"maxOutputTokens":    prompt.MaxOutputTokens,
		},
		"store": false,
	})
	if err != nil {
		return nil, Usage{}, ErrUnavailable
	}
	model := strings.TrimPrefix(p.Model, "models/")
	endpoint := "https://generativelanguage.googleapis.com/v1beta/models/" + url.PathEscape(model) + ":generateContent"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, Usage{}, ErrUnavailable
	}
	req.Header.Set("x-goog-api-key", p.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, Usage{}, ErrUnavailable
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, Usage{}, ErrRateLimit
	case resp.StatusCode >= 500:
		return nil, Usage{}, ErrUnavailable
	case resp.StatusCode != http.StatusOK:
		return nil, Usage{}, ErrProvider
	}

	var result geminiResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1024*1024)).Decode(&result); err != nil {
		return nil, Usage{}, ErrProvider
	}
	stats := result.UsageMetadata
	usage := Usage{InputTokens: stats.PromptTokens, OutputTokens: stats.CandidateTokens + stats.ThoughtTokens}
	if reason := result.PromptFeedback.BlockReason; reason != "" && reason != "BLOCK_REASON_UNSPECIFIED" {
		return nil, usage, ErrProvider
	}
	if len(result.Candidates) == 0 {
		return nil, usage, ErrInvalidOutput
	}
	candidate := result.Candidates[0] // Gemini returns one candidate by default.
	switch candidate.FinishReason {
	case "STOP":
		var text strings.Builder
		for _, part := range candidate.Content.Parts {
			if !part.Thought {
				text.WriteString(part.Text)
			}
		}
		data := json.RawMessage(text.String())
		if json.Valid(data) {
			return data, usage, nil
		}
	case "MAX_TOKENS", "CONTINUATION", "MALFORMED_RESPONSE", "", "FINISH_REASON_UNSPECIFIED":
		// Incomplete or malformed output may be retried by the engine.
	default:
		return nil, usage, ErrProvider
	}
	return nil, usage, ErrInvalidOutput
}
