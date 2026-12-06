package listening

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"path/filepath"
	"strings"
)

// ValidateImageMedia validates uploaded situation/option images (PNG, JPEG, WebP)
// with bounded size and pixel dimensions to prevent decompression bombs.
func ValidateImageMedia(name, declaredType string, source io.Reader) ([]byte, string, string, error) {
	data, err := io.ReadAll(io.LimitReader(source, int64(MaxImageBytes)+1))
	if err != nil {
		return nil, "", "", FieldErrors{"file": "File tidak dapat dibaca."}
	}
	if len(data) > MaxImageBytes {
		return nil, "", "", ErrTooLarge
	}
	invalid := func() ([]byte, string, string, error) {
		return nil, "", "", FieldErrors{"file": "File kosong, rusak, atau format tidak didukung (PNG/JPG/WebP)."}
	}
	if len(data) == 0 {
		return invalid()
	}

	ext := strings.ToLower(filepath.Ext(name))
	contentType, _, err := mime.ParseMediaType(declaredType)
	if declaredType != "" && err != nil {
		return invalid()
	}

	if isWebP(data) {
		w, h, ok := parseWebPDimensions(data)
		if !ok || w <= 0 || h <= 0 || int64(w)*int64(h) > 16*1024*1024 || ext != ".webp" {
			return invalid()
		}
		if contentType != "" && contentType != "image/webp" {
			return invalid()
		}
		return data, "image/webp", ".webp", nil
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

func isWebP(data []byte) bool {
	return len(data) >= 16 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

func parseWebPDimensions(data []byte) (int, int, bool) {
	if !isWebP(data) {
		return 0, 0, false
	}
	chunk := string(data[12:16])
	switch chunk {
	case "VP8X":
		if len(data) < 30 {
			return 0, 0, false
		}
		w := 1 + (int(data[24]) | int(data[25])<<8 | int(data[26])<<16)
		h := 1 + (int(data[27]) | int(data[28])<<8 | int(data[29])<<16)
		return w, h, true
	case "VP8 ":
		if len(data) < 30 || data[23] != 0x9d || data[24] != 0x01 || data[25] != 0x2a {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff)
		return w, h, true
	case "VP8L":
		if len(data) < 25 || data[20] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, true
	default:
		return 0, 0, false
	}
}
