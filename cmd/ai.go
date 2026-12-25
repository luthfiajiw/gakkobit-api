package main

import (
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"nihon-no-hikari-api/config"
	"nihon-no-hikari-api/pkg/ai"

	"github.com/jackc/pgx/v5/pgxpool"
)

func contentAI(cfg *config.Config, pool *pgxpool.Pool) *ai.Engine {
	if !cfg.AIEnabled {
		return nil
	}
	validPrice := func(value float64) bool { return value > 0 && value <= 1_000_000 && !math.IsNaN(value) }
	if strings.TrimSpace(cfg.AIKey) == "" || strings.TrimSpace(cfg.AIModel) == "" ||
		!validPrice(cfg.AIBudget) || !validPrice(cfg.AIInputPrice) || !validPrice(cfg.AIOutputPrice) ||
		cfg.AITimeout <= 0 || cfg.AITimeout > 2*time.Minute || cfg.AIPerMinute < 1 ||
		cfg.AIPerDay < 1 || cfg.AIRetries < 0 || cfg.AIRetries > 1 {
		slog.Warn("AI generation disabled: incomplete or invalid server configuration")
		return nil
	}
	client := &http.Client{
		Timeout:       cfg.AITimeout + 10*time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	var provider ai.Provider
	switch cfg.AIProvider {
	case "openai":
		provider = ai.OpenAI{Key: cfg.AIKey, Model: cfg.AIModel, Client: client}
	case "gemini":
		provider = ai.Gemini{Key: cfg.AIKey, Model: cfg.AIModel, Client: client}
	default:
		slog.Warn("AI generation disabled: unsupported provider", "provider", cfg.AIProvider)
		return nil
	}
	return &ai.Engine{
		Provider: provider, Log: ai.PostgresLedger{Pool: pool}, Model: cfg.AIModel,
		Timeout: cfg.AITimeout, Retries: cfg.AIRetries, PerMinute: cfg.AIPerMinute, PerDay: cfg.AIPerDay,
		Budget: cfg.AIBudget, InputPrice: cfg.AIInputPrice, OutputPrice: cfg.AIOutputPrice,
	}
}
