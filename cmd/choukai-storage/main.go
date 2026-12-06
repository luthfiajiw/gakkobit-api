// Explicit provisioning for Choukai audio and image buckets; never runs on API startup.
package main

import (
	"context"
	"log"
	"os"
	"time"

	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/supabasestorage"

	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()
	client := supabasestorage.New(os.Getenv("SUPABASE_URL"), os.Getenv("SUPABASE_SERVICE_ROLE_KEY"), nil)
	if !client.Enabled() {
		log.Fatal("Set SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY before provisioning buckets")
	}

	audioBucket := os.Getenv("SUPABASE_CHOUKAI_AUDIO_BUCKET")
	if audioBucket == "" {
		audioBucket = "choukai-audio"
	}
	imageBucket := os.Getenv("SUPABASE_CHOUKAI_IMAGE_BUCKET")
	if imageBucket == "" {
		imageBucket = "choukai-images"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	err := client.EnsureBuckets(ctx, []supabasestorage.Bucket{
		{
			ID:               audioBucket,
			Name:             audioBucket,
			Public:           true,
			FileSizeLimit:    listening.MaxAudioBytes,
			AllowedMIMETypes: []string{"audio/mpeg"},
		},
		{
			ID:               imageBucket,
			Name:             imageBucket,
			Public:           true,
			FileSizeLimit:    listening.MaxImageBytes,
			AllowedMIMETypes: []string{"image/png", "image/jpeg", "image/webp"},
		},
	})
	if err != nil {
		log.Fatalf("Choukai bucket setup failed: %v", err)
	}
	log.Printf("Choukai public buckets configured (%s, %s)", audioBucket, imageBucket)
}
