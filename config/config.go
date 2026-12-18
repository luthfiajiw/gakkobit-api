package config

import (
	"time"

	"github.com/joho/godotenv"
	"github.com/kelseyhightower/envconfig"
)

type Config struct {
	Port                 string        `envconfig:"SERVER_PORT" default:":8000"`
	ShutdownTimeout      time.Duration `envconfig:"SHUTDOWN_TIMEOUT" default:"10s"`
	DBSource             string        `envconfig:"DB_SOURCE" required:"true"`
	JWTSecretKey         string        `envconfig:"JWT_SECRET_KEY" required:"true"`
	JWTRefreshSecretKey  string        `envconfig:"JWT_REFRESH_SECRET_KEY" required:"true"`
	AccessTokenDuration  time.Duration `envconfig:"ACCESS_TOKEN_DURATION" default:"15m"`
	RefreshTokenDuration time.Duration `envconfig:"REFRESH_TOKEN_DURATION" default:"24h"`
	SessionCacheTTL      time.Duration `envconfig:"SESSION_CACHE_TTL" default:"30s"`
	GoogleClientID       string        `envconfig:"GOOGLE_CLIENT_ID"`
	AzureSpeechKey         string        `envconfig:"AZURE_SPEECH_KEY"`
	AzureSpeechRegion      string        `envconfig:"AZURE_SPEECH_REGION"`
	SpeakingDailyQuota     int           `envconfig:"SPEAKING_DAILY_QUOTA" default:"50"`
	SpeakingMaxDurationSec int           `envconfig:"SPEAKING_MAX_DURATION_SEC" default:"15"`
	SupabaseURL            string        `envconfig:"SUPABASE_URL"`
	SupabaseServiceKey     string        `envconfig:"SUPABASE_SERVICE_ROLE_KEY"`
	KotobaCoverBucket      string        `envconfig:"SUPABASE_KOTOBA_COVER_BUCKET" default:"kotoba-covers"`
	ChoukaiAudioBucket     string        `envconfig:"SUPABASE_CHOUKAI_AUDIO_BUCKET" default:"choukai-audio"`
	ChoukaiImageBucket     string        `envconfig:"SUPABASE_CHOUKAI_IMAGE_BUCKET" default:"choukai-images"`
	CertificateBucket      string        `envconfig:"SUPABASE_CERTIFICATE_BUCKET"`
	CertificateIssuance    bool          `envconfig:"FEATURE_CERTIFICATES" default:"true"`
	SMTPHost               string        `envconfig:"SMTP_HOST"`
	SMTPPort               string        `envconfig:"SMTP_PORT" default:"587"`
	SMTPUsername           string        `envconfig:"SMTP_USER"`
	SMTPPassword           string        `envconfig:"SMTP_PASS"`
	SMTPFrom               string        `envconfig:"SMTP_FROM"`
	AppBaseURL             string        `envconfig:"APP_BASE_URL" default:"http://localhost:5173"`
	NotificationHMACSecret string        `envconfig:"NOTIFICATION_HMAC_SECRET"`
}

func LoadConfig() (*Config, error) {
	_ = godotenv.Load()

	var cfg Config
	err := envconfig.Process("", &cfg)
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}
