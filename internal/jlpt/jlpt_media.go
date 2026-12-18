package jlpt

import (
	"io"
	"mime"
	"path/filepath"
	"strings"

	"nihon-no-hikari-api/internal/listening"
)

// ValidateAudioMP3 validates a manually uploaded MP3 file (ID3v2 tag or MPEG audio frame sync).
func ValidateAudioMP3(name, declaredType string, source io.Reader) ([]byte, string, string, error) {
	data, err := io.ReadAll(io.LimitReader(source, int64(MaxAudioBytes)+1))
	if err != nil {
		return nil, "", "", FieldErrors{"file": "File audio tidak dapat dibaca."}
	}
	if len(data) > MaxAudioBytes {
		return nil, "", "", ErrTooLarge
	}
	if len(data) < 4 {
		return nil, "", "", FieldErrors{"file": "File audio kosong atau bukan MP3 yang valid."}
	}

	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".mp3" {
		return nil, "", "", FieldErrors{"file": "Format audio harus .mp3 (audio/mpeg)."}
	}

	if declaredType != "" {
		ct, _, err := mime.ParseMediaType(declaredType)
		if err != nil || (ct != "audio/mpeg" && ct != "audio/mp3" && ct != "application/octet-stream") {
			return nil, "", "", FieldErrors{"file": "Content-Type audio harus audio/mpeg."}
		}
	}

	if !isMP3Bytes(data) {
		return nil, "", "", FieldErrors{"file": "Header file bukan MP3 yang valid."}
	}
	return data, "audio/mpeg", ".mp3", nil
}

func isMP3Bytes(data []byte) bool {
	if len(data) >= 3 && data[0] == 'I' && data[1] == 'D' && data[2] == '3' {
		return true
	}
	// MPEG audio frame sync: 11 set bits (0xFF followed by 0xE0..0xFF)
	if len(data) >= 2 && data[0] == 0xFF && (data[1]&0xE0) == 0xE0 {
		return true
	}
	return false
}

// ValidateImageMedia delegates to Choukai's image validator to ensure consistent limits and MIME checks.
func ValidateImageMedia(name, declaredType string, source io.Reader) ([]byte, string, string, error) {
	data, ct, ext, err := listening.ValidateImageMedia(name, declaredType, source)
	if err != nil {
		if err == listening.ErrTooLarge {
			return nil, "", "", ErrTooLarge
		}
		var lfe listening.FieldErrors
		if fe, ok := err.(listening.FieldErrors); ok {
			lfe = fe
			out := FieldErrors{}
			for k, v := range lfe {
				out[k] = v
			}
			return nil, "", "", out
		}
		return nil, "", "", FieldErrors{"file": err.Error()}
	}
	return data, ct, ext, nil
}
