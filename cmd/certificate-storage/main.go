package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"
	"nihon-no-hikari-api/pkg/supabasestorage"
)

func main() {
	_ = godotenv.Load()
	bucket := os.Getenv("SUPABASE_CERTIFICATE_BUCKET")
	client := supabasestorage.New(os.Getenv("SUPABASE_URL"), os.Getenv("SUPABASE_SERVICE_ROLE_KEY"), nil)
	if bucket == "" || !client.Enabled() {
		log.Fatal("Set SUPABASE_CERTIFICATE_BUCKET, SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.EnsureBuckets(ctx, []supabasestorage.Bucket{{
		ID: bucket, Name: bucket, Public: false, FileSizeLimit: 2_000_000, AllowedMIMETypes: []string{"application/pdf"},
	}}); err != nil {
		log.Fatal(err)
	}
	log.Printf("Private certificate bucket configured (%s)", bucket)
}
