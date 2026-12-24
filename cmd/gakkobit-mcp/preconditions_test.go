package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestSnapshotIgnoresSignedURLsAndRejectsIncompleteState(t *testing.T) {
	id := "e24e263d-74ae-4704-87b4-8d3bdc1553fc"
	first := json.RawMessage(`{"success":true,"data":{"id":"` + id + `","version":2,"is_published":false,"image_url":"https://invalid/old"}}`)
	second := json.RawMessage(`{"success":true,"data":{"id":"` + id + `","version":2,"is_published":false,"image_url":"https://invalid/new"}}`)
	a, err := snapshot(first, "listening", id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := snapshot(second, "listening", id)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("signed URL altered precondition: %v", err)
	}
	for _, raw := range []string{`{"success":true,"data":{"id":"` + id + `","is_published":false}}`, `{"success":true,"data":{"id":"` + id + `","version":2}}`, `{"success":true,"data":{"id":"` + id + `","version":2,"is_published":true}}`} {
		if _, err := snapshot(json.RawMessage(raw), "listening", id); err == nil {
			t.Fatal("accepted unsafe or incomplete state")
		}
	}
	changed := json.RawMessage(`{"success":true,"data":{"id":"` + id + `","version":3,"is_published":false}}`)
	c, err := snapshot(changed, "listening", id)
	if err != nil || bytes.Equal(a, c) {
		t.Fatal("failed to detect changed version")
	}
}
func TestGroupSnapshotIgnoresSignedURLs(t *testing.T) {
	id := "e24e263d-74ae-4704-87b4-8d3bdc1553fc"
	first := json.RawMessage(`{"success":true,"data":{"id":"` + id + `","updated_at":"2026-01-01T00:00:00Z","audio_url":"old"}}`)
	second := json.RawMessage(`{"success":true,"data":{"id":"` + id + `","updated_at":"2026-01-01T00:00:00Z","audio_url":"new"}}`)
	a, err := groupSnapshot(first, id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := groupSnapshot(second, id)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("signed URL changed snapshot: %v", err)
	}
	if _, err := groupSnapshot(json.RawMessage(`{"success":true,"data":{"id":"`+id+`"}}`), id); err == nil {
		t.Fatal("accepted absent updated_at")
	}
}
