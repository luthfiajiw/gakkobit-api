package kotoba

import (
	"bytes"
	"context"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"nihon-no-hikari-api/pkg/supabasestorage"

	"github.com/google/uuid"
)

// This smoke test exercises actual HTTP object upload, public object download, and image
// decoding without using production credentials.
func TestPublicMediaHTTPRoundTrip(t *testing.T) {
	objects := map[string][]byte{}
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/storage/v1/object/"):
			if r.Header.Get("Authorization") != "Bearer server-only" {
				w.WriteHeader(401)
				return
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			objects[strings.TrimPrefix(r.URL.Path, "/storage/v1/object/")] = data
			w.WriteHeader(201)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/storage/v1/object/public/"):
			if r.Header.Get("Authorization") != "" {
				t.Error("public GET should not carry server credentials")
			}
			key := strings.TrimPrefix(r.URL.Path, "/storage/v1/object/public/")
			data, ok := objects[key]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(data)
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	storage := supabasestorage.New(server.URL, "server-only", nil)
	svc := NewService(transactionStub{}, &repositoryStub{}, storage, "covers")
	data := pngFixture(t)
	media, err := svc.Upload(context.Background(), uuid.New(), "cover", "cover.png", "image/png", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(media.URL, server.URL+"/storage/v1/object/public/") || media.URLExpiresAt != nil {
		t.Fatalf("unexpected public upload metadata: %+v", media)
	}
	res, err := server.Client().Get(media.URL)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || !bytes.Equal(data, actual) {
		t.Fatalf("public media download failed: %v", err)
	}
	if _, _, err := image.Decode(bytes.NewReader(actual)); err != nil {
		t.Fatal("public cover does not display", err)
	}
}

func FuzzMediaValidation(f *testing.F) {
	f.Add([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a})
	f.Add([]byte{0xff, 0xd8, 0xff, 0xe0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > MaxCoverBytes {
			return
		}
		_, _, _, _ = ValidateMedia("cover", "cover.png", "image/png", bytes.NewReader(data))
	})
}
