package kotoba

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"path/filepath"
	"strings"
)

// ValidateMedia bounds reads independently of multipart headers. Image decoding
// is also bounded by pixel count to avoid compressed image decompression bombs.
func ValidateMedia(kind, name, declaredType string, source io.Reader) ([]byte, string, string, error) {
	if kind != "cover" {
		return nil, "", "", FieldErrors{"kind": "Jenis media harus cover."}
	}
	data, err := io.ReadAll(io.LimitReader(source, int64(MaxCoverBytes)+1))
	if err != nil {
		return nil, "", "", FieldErrors{"file": "File tidak dapat dibaca."}
	}
	if len(data) > MaxCoverBytes {
		return nil, "", "", ErrTooLarge
	}
	invalid := func() ([]byte, string, string, error) {
		return nil, "", "", FieldErrors{"file": "File kosong, rusak, atau formatnya tidak sesuai."}
	}
	if len(data) == 0 {
		return invalid()
	}
	ext := strings.ToLower(filepath.Ext(name))
	contentType, _, err := mime.ParseMediaType(declaredType)
	if declaredType != "" && err != nil {
		return invalid()
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 16*1024*1024 {
		return invalid()
	}
	expected := "image/" + format
	if (format != "png" && format != "jpeg") || (format == "png" && ext != ".png") || (format == "jpeg" && ext != ".jpg" && ext != ".jpeg") {
		return invalid()
	}
	if contentType != "" && contentType != expected {
		return invalid()
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return invalid()
	}
	if format == "jpeg" {
		ext = ".jpg"
	}
	return data, expected, ext, nil
}
