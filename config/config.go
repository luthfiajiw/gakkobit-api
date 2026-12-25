package config

import (
	"time"

	"github.com/joho/godotenv"
	"github.com/kelseyhightower/envconfig"
)

type Config struct {
	Port                   string        `envconfig:"SERVER_PORT" default:":8000"`
	ShutdownTimeout        time.Duration `envconfig:"SHUTDOWN_TIMEOUT" default:"10s"`
	DBSource               string        `envconfig:"DB_SOURCE" required:"true"`
	JWTSecretKey           string        `envconfig:"JWT_SECRET_KEY" required:"true"`
	JWTRefreshSecretKey    string        `envconfig:"JWT_REFRESH_SECRET_KEY" required:"true"`
	AccessTokenDuration    time.Duration `envconfig:"ACCESS_TOKEN_DURATION" default:"15m"`
	RefreshTokenDuration   time.Duration `envconfig:"REFRESH_TOKEN_DURATION" default:"24h"`
	SessionCacheTTL        time.Duration `envconfig:"SESSION_CACHE_TTL" default:"30s"`
	GoogleClientID         string        `envconfig:"GOOGLE_CLIENT_ID"`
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
	AIEnabled              bool          `envconfig:"AI_ENABLED"`
	AIProvider             string        `envconfig:"AI_PROVIDER" default:"openai"`
	AIModel                string        `envconfig:"AI_MODEL"`
	AIKey                  string        `envconfig:"AI_API_KEY"`
	AITimeout              time.Duration `envconfig:"AI_REQUEST_TIMEOUT" default:"90s"`
	AIRetries              int           `envconfig:"AI_MAX_RETRIES" default:"1"`
	AIPerMinute            int           `envconfig:"AI_RATE_LIMIT_PER_MINUTE" default:"5"`
	AIPerDay               int           `envconfig:"AI_DAILY_REQUEST_LIMIT" default:"100"`
	AIBudget               float64       `envconfig:"AI_MONTHLY_BUDGET_USD" default:"50"`
	AIInputPrice           float64       `envconfig:"AI_INPUT_USD_PER_MILLION"`
	AIOutputPrice          float64       `envconfig:"AI_OUTPUT_USD_PER_MILLION"`
	AIQuestionEnabled      bool          `envconfig:"AI_QUESTION_ENABLED" default:"true"`
	AIKotobaEnabled        bool          `envconfig:"AI_KOTOBA_ENABLED" default:"true"`
	AIReadingEnabled       bool          `envconfig:"AI_READING_ENABLED" default:"true"`
	AIGrammarEnabled       bool          `envconfig:"AI_GRAMMAR_ENABLED" default:"true"`
	AIListeningEnabled     bool          `envconfig:"AI_LISTENING_ENABLED" default:"true"`
	AIKanjiEnabled              bool          `envconfig:"AI_KANJI_ENABLED" default:"true"`
	AIJLPTEnabled               bool          `envconfig:"AI_JLPT_ENABLED" default:"true"`
	UserLevelEnabled            bool          `envconfig:"USER_LEVEL_ENABLED" default:"true"`
	CourseActivityEditorEnabled bool          `envconfig:"COURSE_ACTIVITY_EDITOR_ENABLED" default:"true"`
	LearningPathEnabled         bool          `envconfig:"LEARNING_PATH_ENABLED" default:"true"`
	LearningAccessEnforced      bool          `envconfig:"LEARNING_ACCESS_ENFORCED" default:"false"`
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
