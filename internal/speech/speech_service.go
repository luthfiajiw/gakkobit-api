package speech

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"nihon-no-hikari-api/config"
)

type TokenExchanger interface {
	ExchangeToken(ctx context.Context) (TokenData, error)
}

var (
	ErrNotConfigured   = errors.New("fitur suara belum dikonfigurasi")
	ErrUpstreamTimeout = errors.New("layanan suara terlalu lama merespons")
	ErrUpstreamFailure = errors.New("layanan suara gagal membuat token")
)

type TokenData struct {
	Token     string    `json:"token"`
	Region    string    `json:"region"`
	ExpiresAt time.Time `json:"expires_at"`
}

var regionPattern = regexp.MustCompile(`^[a-z][a-z0-9]{1,40}$`)

// Service handles Azure Speech STS token exchange independently from HTTP transport concerns.
type Service struct {
	key    string
	region string
	client *http.Client
	now    func() time.Time
}

func NewService(cfg *config.Config) *Service {
	return &Service{
		key:    strings.TrimSpace(cfg.AzureSpeechKey),
		region: strings.TrimSpace(cfg.AzureSpeechRegion),
		now:    time.Now,
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// ExchangeToken exchanges the configured Azure Speech subscription key for a short-lived
// STS authorization token (9-minute conservative client lifetime). It never leaks secrets
// or upstream response bodies and never follows HTTP redirects.
func (s *Service) ExchangeToken(ctx context.Context) (TokenData, error) {
	if s.key == "" || !regionPattern.MatchString(s.region) {
		return TokenData{}, ErrNotConfigured
	}
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	// Start the conservative lifetime before exchanging the key, not after network latency.
	issuedAt := nowFn()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://"+s.region+".api.cognitive.microsoft.com/sts/v1.0/issueToken", nil)
	if err != nil {
		return TokenData{}, ErrNotConfigured
	}
	req.Header.Set("Ocp-Apim-Subscription-Key", s.key)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.client.Do(req)
	if err != nil {
		var timeout net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
			return TokenData{}, ErrUpstreamTimeout
		}
		return TokenData{}, ErrUpstreamFailure
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		_ = res.Body.Close()
	}()
	if res.StatusCode != http.StatusOK {
		return TokenData{}, ErrUpstreamFailure
	}
	const maxTokenSize = 16 * 1024
	body, err := io.ReadAll(io.LimitReader(res.Body, maxTokenSize+1))
	if err != nil {
		var timeout net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
			return TokenData{}, ErrUpstreamTimeout
		}
		return TokenData{}, ErrUpstreamFailure
	}
	token := strings.TrimSpace(string(body))
	if len(body) > maxTokenSize || token == "" || strings.ContainsAny(token, "\r\n") {
		return TokenData{}, ErrUpstreamFailure
	}
	return TokenData{
		Token:     token,
		Region:    s.region,
		ExpiresAt: issuedAt.Add(9 * time.Minute),
	}, nil
}
