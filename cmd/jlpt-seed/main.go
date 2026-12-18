// Explicit JLPT starter mock package seeder (N5 Paket #1 & N4 Paket #1, both free teasers).
// Never runs on API startup; invoke manually via `go run ./cmd/jlpt-seed`.
package main

import (
	"context"
	"log"

	"nihon-no-hikari-api/config"
	"nihon-no-hikari-api/internal/jlpt"
	"nihon-no-hikari-api/pkg/db"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("Can't load config: %v", err)
	}

	pool, err := db.NewPostgresPool(cfg.DBSource)
	if err != nil {
		log.Fatalf("Can't connect to database: %v", err)
	}
	defer pool.Close()

	tx := db.NewTx(pool)
	repo := jlpt.NewRepository(pool)
	pRepo := jlpt.NewPlacementRepository(pool)
	svc := jlpt.NewService(tx, repo, nil, nil, nil, nil, cfg.ChoukaiAudioBucket, cfg.ChoukaiImageBucket)

	summary, err := jlpt.SeedStarterPackages(context.Background(), svc, repo)
	if err != nil {
		log.Fatalf("Seed JLPT starter packages failed: %v", err)
	}
	pSummary, err := jlpt.SeedStarterPlacementPools(context.Background(), svc, pRepo)
	if err != nil {
		log.Fatalf("Seed JLPT placement pools failed: %v", err)
	}
	log.Printf("JLPT seed complete: mock(created=%v skipped=%v) placement(created=%v skipped=%v)",
		summary.CreatedPackages, summary.SkippedPackages, pSummary.CreatedStages, pSummary.SkippedStages)
}
