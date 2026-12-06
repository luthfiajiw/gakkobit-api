package listening

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	DefaultVoiceName = "ja-JP-NanamiNeural"
	azureOutputFmt   = "audio-24khz-48kbitrate-mono-mp3"
)

var SupportedVoices = []VoiceInfo{
	{Name: "ja-JP-NanamiNeural", Gender: "female", Label: "Nanami", Description: "Perempuan — Standar / Narator"},
	{Name: "ja-JP-KeitaNeural", Gender: "male", Label: "Keita", Description: "Laki-laki — Standar"},
	{Name: "ja-JP-AoiNeural", Gender: "female", Label: "Aoi", Description: "Perempuan — Muda / Ramah"},
	{Name: "ja-JP-DaichiNeural", Gender: "male", Label: "Daichi", Description: "Laki-laki — Tenang"},
	{Name: "ja-JP-MayuNeural", Gender: "female", Label: "Mayu", Description: "Perempuan — Lembut"},
	{Name: "ja-JP-NaokiNeural", Gender: "male", Label: "Naoki", Description: "Laki-laki — Tegas"},
	{Name: "ja-JP-ShioriNeural", Gender: "female", Label: "Shiori", Description: "Perempuan — Ceria"},
}

var validAzureRegion = regexp.MustCompile(`^[a-z0-9-]{2,40}$`)

func IsValidVoice(name string) bool {
	for _, v := range SupportedVoices {
		if v.Name == name {
			return true
		}
	}
	return false
}

// ComputeScriptHash hashes only speech-affecting fields (voice, text, pause_ms)
// so editing speaker labels or furigana does not trigger unnecessary TTS re-renders.
func ComputeScriptHash(turns []ScriptTurn) string {
	type canonicalTurn struct {
		Voice   string `json:"voice"`
		Text    string `json:"text"`
		PauseMs int    `json:"pause_ms"`
	}
	canonical := make([]canonicalTurn, len(turns))
	for i, t := range turns {
		canonical[i] = canonicalTurn{
			Voice:   strings.TrimSpace(t.Voice),
			Text:    strings.TrimSpace(t.Text),
			PauseMs: t.PauseMs,
		}
	}
	raw, _ := json.Marshal(canonical)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func ComputeOptionScriptHash(voice, scriptText string) string {
	if voice == "" {
		voice = DefaultVoiceName
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(voice) + "\x00" + strings.TrimSpace(scriptText)))
	return hex.EncodeToString(sum[:])
}

// BuildSSML constructs XML-escaped multi-voice SSML 1.0 for Azure Cognitive Services TTS.
func BuildSSML(turns []ScriptTurn) (string, error) {
	if len(turns) == 0 {
		return "", errors.New("script tidak boleh kosong")
	}
	var buf bytes.Buffer
	buf.WriteString(`<speak version="1.0" xml:lang="ja-JP" xmlns="http://www.w3.org/2001/10/synthesis">`)
	for i, t := range turns {
		voice := strings.TrimSpace(t.Voice)
		text := strings.TrimSpace(t.Text)
		if !IsValidVoice(voice) {
			return "", fmt.Errorf("giliran %d: suara %q tidak didukung", i+1, voice)
		}
		if text == "" {
			return "", fmt.Errorf("giliran %d: teks tidak boleh kosong", i+1)
		}
		if t.PauseMs < 0 || t.PauseMs > MaxPauseMs {
			return "", fmt.Errorf("giliran %d: pause_ms di luar batas 0..%d", i+1, MaxPauseMs)
		}
		buf.WriteString(`<voice name="`)
		buf.WriteString(voice)
		buf.WriteString(`">`)
		if err := xml.EscapeText(&buf, []byte(text)); err != nil {
			return "", err
		}
		if t.PauseMs > 0 {
			fmt.Fprintf(&buf, `<break time="%dms"/>`, t.PauseMs)
		}
		buf.WriteString(`</voice>`)
	}
	buf.WriteString(`</speak>`)
	return buf.String(), nil
}

type TTSRenderer interface {
	Enabled() bool
	RenderSSML(ctx context.Context, ssml string) ([]byte, error)
}

type AzureTTSRenderer struct {
	key    string
	region string
	http   *http.Client
}

func NewAzureTTSRenderer(key, region string, client *http.Client) *AzureTTSRenderer {
	cleanRegion := strings.ToLower(strings.TrimSpace(region))
	if !validAzureRegion.MatchString(cleanRegion) {
		cleanRegion = ""
	}
	c := http.Client{Timeout: 45 * time.Second}
	if client != nil {
		c = *client
		if c.Timeout == 0 {
			c.Timeout = 45 * time.Second
		}
	}
	// Never forward subscription keys across redirects.
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &AzureTTSRenderer{
		key:    strings.TrimSpace(key),
		region: cleanRegion,
		http:   &c,
	}
}

func (r *AzureTTSRenderer) Enabled() bool {
	return r != nil && r.key != "" && r.region != ""
}

func (r *AzureTTSRenderer) RenderSSML(ctx context.Context, ssml string) ([]byte, error) {
	if !r.Enabled() {
		return nil, ErrServiceUnavailable
	}
	endpoint := fmt.Sprintf("https://%s.tts.speech.microsoft.com/cognitiveservices/v1", r.region)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(ssml))
	if err != nil {
		return nil, ErrUpstreamFailure
	}
	req.Header.Set("Ocp-Apim-Subscription-Key", r.key)
	req.Header.Set("Content-Type", "application/ssml+xml")
	req.Header.Set("X-Microsoft-OutputFormat", azureOutputFmt)
	req.Header.Set("User-Agent", "gakkobit-api")

	res, err := r.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUpstreamFailure
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		// Never leak upstream response body or subscription details.
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil, fmt.Errorf("%w: status HTTP %d", ErrUpstreamFailure, res.StatusCode)
	}

	audio, err := io.ReadAll(io.LimitReader(res.Body, int64(MaxAudioBytes)+1))
	if err != nil || len(audio) == 0 || len(audio) > MaxAudioBytes {
		return nil, ErrUpstreamFailure
	}
	return audio, nil
}
