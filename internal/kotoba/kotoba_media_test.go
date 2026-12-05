package kotoba

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func pngFixture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestMediaValidation(t *testing.T) {
	pngData := pngFixture(t)
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, kind, filename, mime string
		data                       []byte
		valid, large               bool
	}{
		{name: "png", kind: "cover", filename: "cover.png", mime: "image/png", data: pngData, valid: true},
		{name: "jpeg", kind: "cover", filename: "cover.jpeg", mime: "image/jpeg", data: jpg.Bytes(), valid: true},
		{name: "exact image size", kind: "cover", filename: "cover.png", mime: "image/png", data: append(append([]byte{}, pngData...), make([]byte, MaxCoverBytes-len(pngData))...), valid: true},
		{name: "large cover", kind: "cover", filename: "cover.png", data: make([]byte, MaxCoverBytes+1), large: true},
		{name: "empty", kind: "cover", filename: "cover.png"},
		{name: "mime spoof", kind: "cover", filename: "cover.png", mime: "image/jpeg", data: pngData},
		{name: "extension spoof", kind: "cover", filename: "cover.jpg", mime: "image/png", data: pngData},
		{name: "image truncation", kind: "cover", filename: "cover.png", mime: "image/png", data: pngData[:len(pngData)-20]},
		{name: "rejected audio kind", kind: "audio", filename: "word.mp3", mime: "audio/mpeg", data: pngData},
		{name: "bad kind", kind: "video", filename: "cover.png", data: pngData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, mime, _, err := ValidateMedia(tc.kind, tc.filename, tc.mime, bytes.NewReader(tc.data))
			if tc.valid {
				if err != nil || len(data) != len(tc.data) || mime == "" {
					t.Fatalf("valid file rejected: %v", err)
				}
			} else if err == nil {
				t.Fatal("invalid file accepted")
			}
			if tc.large && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("want payload too large: %v", err)
			}
		})
	}
}
