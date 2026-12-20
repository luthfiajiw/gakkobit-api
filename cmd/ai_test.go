package main

import (
	"testing"
	"time"

	"nihon-no-hikari-api/config"
	"nihon-no-hikari-api/pkg/ai"
)

func TestContentAISelectsConfiguredProvider(t *testing.T) {
	cfg := &config.Config{
		AIEnabled: true, AIProvider: "gemini", AIKey: "test", AIModel: "gemini-3.1-flash-lite",
		AIBudget: 5, AIInputPrice: 0.25, AIOutputPrice: 1.5,
		AITimeout: 90 * time.Second, AIPerMinute: 5, AIPerDay: 100,
	}
	engine := contentAI(cfg, nil)
	if engine == nil {
		t.Fatal("Gemini configuration was disabled")
	}
	provider, ok := engine.Provider.(ai.Gemini)
	if !ok || provider.Key != cfg.AIKey || provider.Model != cfg.AIModel || engine.Model != cfg.AIModel {
		t.Fatalf("Gemini not configured correctly")
	}
	cfg.AIProvider, cfg.AIModel = "openai", "openai-model"
	engine = contentAI(cfg, nil)
	if engine == nil {
		t.Fatal("OpenAI configuration was disabled")
	}
	if _, ok := engine.Provider.(ai.OpenAI); !ok {
		t.Fatalf("expected OpenAI provider, got %T", engine.Provider)
	}
	cfg.AIProvider = "unknown"
	if contentAI(cfg, nil) != nil {
		t.Fatal("an unsupported provider should disable AI")
	}
}
