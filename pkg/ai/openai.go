package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
)

type OpenAI struct {
	Key, Model string
	Client     *http.Client
}

func (p OpenAI) Generate(ctx context.Context, prompt Prompt) (json.RawMessage, Usage, error) {
	body, err := json.Marshal(map[string]any{
		"model": p.Model, "store": false,
		"instructions": prompt.Instructions, "input": string(prompt.Input),
		"max_output_tokens": prompt.MaxOutputTokens,
		"text": map[string]any{"format": map[string]any{
			"type": "json_schema", "name": prompt.Name, "strict": true, "schema": prompt.Schema,
		}},
	})
	if err != nil {
		return nil, Usage{}, ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/responses", bytes.NewReader(body))
	if err != nil {
		return nil, Usage{}, ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+p.Key)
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
	var result struct {
		Status string `json:"status"`
		Usage  Usage  `json:"usage"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1024*1024)).Decode(&result); err != nil {
		return nil, Usage{}, ErrProvider
	}
	if result.Status == "completed" {
		for _, item := range result.Output {
			for _, content := range item.Content {
				if item.Type == "message" && content.Type == "output_text" && json.Valid([]byte(content.Text)) {
					return json.RawMessage(content.Text), result.Usage, nil
				}
			}
		}
	}
	return nil, result.Usage, ErrInvalidOutput
}
