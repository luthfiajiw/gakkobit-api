package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"nihon-no-hikari-api/internal/learningaccess"
	"os"
	"os/signal"
	"runtime/debug"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"nihon-no-hikari-api/config"
	_ "nihon-no-hikari-api/docs"
	"nihon-no-hikari-api/internal/achievement"
	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/auth"
	"nihon-no-hikari-api/internal/certificate"
	"nihon-no-hikari-api/internal/course"
	"nihon-no-hikari-api/internal/grammar"
	"nihon-no-hikari-api/internal/jlpt"
	"nihon-no-hikari-api/internal/kanji"
	"nihon-no-hikari-api/internal/kotoba"
	"nihon-no-hikari-api/internal/league"
	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/internal/notification"
	"nihon-no-hikari-api/internal/question"
	"nihon-no-hikari-api/internal/reading"
	"nihon-no-hikari-api/internal/speaking"
	"nihon-no-hikari-api/internal/speech"
	"nihon-no-hikari-api/internal/srs"
	"nihon-no-hikari-api/internal/user"
	"nihon-no-hikari-api/pkg/ai"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/jatokenizer"
	"nihon-no-hikari-api/pkg/mailer"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/supabasestorage"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/go-playground/validator/v10"
	swaggo "github.com/gofiber/contrib/v3/swaggo"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/logger"
	recovermw "github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/google/uuid"
)

var (
	validate      = validator.New()
	bodyValidator = utils.BodyValidator{
		Validator: validate,
	}
)

//go:generate go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g cmd/main.go -d .. -o ../docs --parseDependency --parseInternal

// @title Nihon no Hikari API
// @version 1.0
// @description REST API untuk platform pembelajaran Nihon no Hikari.
// @BasePath /api/v1
// @schemes http https
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Masukkan access token dengan format: Bearer {token}
func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	pool, err := db.NewPostgresPool(cfg.DBSource)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}

	tx := db.NewTx(pool)

	// REPOSITORIES
	userRepo := user.NewRepository(pool)
	authRepo := auth.NewRepository(pool)
	courseRepo := course.NewRepository(pool)
	questionRepo := question.NewRepository(pool)
	kotobaRepo := kotoba.NewRepository(pool)
	kanjiRepo := kanji.NewRepository(pool)
	grammarRepo := grammar.NewRepository(pool)
	readingRepo := reading.NewRepository(pool)
	listeningRepo := listening.NewRepository(pool)
	jlptRepo := jlpt.NewRepository(pool)
	jlptMistakesRepo := jlpt.NewMistakesRepository(pool)
	jlptPlacementRepo := jlpt.NewPlacementRepository(pool)
	speakingRepo := speaking.NewRepository(pool)
	activityRepo := activity.NewRepository(pool)
	srsRepo := srs.NewRepository(pool)
	notificationRepo := notification.NewRepository(pool)

	// SERVICES
	googleVerifier := auth.NewGoogleVerifier(cfg.GoogleClientID)
	authService := auth.NewService(tx, cfg, authRepo, userRepo, googleVerifier)
	userGoogleVerifier := user.GoogleVerifierFunc(func(ctx context.Context, idToken string) (string, string, bool, error) {
		claims, err := googleVerifier.Verify(ctx, idToken)
		return claims.Sub, claims.Email, claims.EmailVerified, err
	})
	smtpMailer := mailer.NewSMTPMailer(mailer.SMTPConfig{
		Host:     cfg.SMTPHost,
		Port:     cfg.SMTPPort,
		Username: cfg.SMTPUsername,
		Password: cfg.SMTPPassword,
		From:     cfg.SMTPFrom,
	})
	userService := user.NewService(tx, userRepo, userGoogleVerifier, smtpMailer)
	activityService := activity.NewServiceWithSpeakingQuota(tx, activityRepo, cfg.SpeakingDailyQuota)
	courseService := course.NewService(tx, courseRepo, questionRepo, activityService)
	questionService := question.NewService(tx, questionRepo, activityService)
	storage := supabasestorage.New(cfg.SupabaseURL, cfg.SupabaseServiceKey, nil)
	levelAccess := srs.NewActiveLevelAccess(pool)
	kotobaService := kotoba.NewService(tx, kotobaRepo, storage, cfg.KotobaCoverBucket)
	kanjiService := kanji.NewService(tx, kanjiRepo, levelAccess)
	grammarService := grammar.NewService(tx, grammarRepo, levelAccess)
	jaTokenizer, err := jatokenizer.NewIPATokenizer()
	if err != nil {
		slog.Error("failed to initialize Japanese tokenizer", "error", err)
		os.Exit(1)
	}
	readingService := reading.NewService(tx, readingRepo, jaTokenizer, levelAccess)
	azureTTS := listening.NewAzureTTSRenderer(cfg.AzureSpeechKey, cfg.AzureSpeechRegion, nil)
	listeningService := listening.NewService(tx, listeningRepo, activityService, levelAccess, azureTTS, storage, cfg.ChoukaiAudioBucket, cfg.ChoukaiImageBucket)
	jlptService := jlpt.NewService(tx, jlptRepo, activityService, levelAccess, azureTTS, storage, cfg.ChoukaiAudioBucket, cfg.ChoukaiImageBucket)
	jlptMistakesService := jlpt.NewMistakesService(tx, jlptMistakesRepo, activityService, storage)
	jlptPlacementService := jlpt.NewPlacementService(tx, jlptPlacementRepo, jlptRepo, jlptMistakesService, storage)
	jlptService.SetMistakesService(jlptMistakesService)
	questionService.SetMistakeRecorder(jlptMistakesService)
	listeningService.SetMistakeRecorder(jlptMistakesService)
	readingService.SetMistakeRecorder(jlptMistakesService)
	grammarService.SetMistakeRecorder(jlptMistakesService)
	kanjiSetResolver := srs.KanjiSetResolverFunc(func(ctx context.Context, setID uuid.UUID) (srs.KanjiSetInfo, error) {
		resolved, err := kanjiService.ResolveSet(ctx, setID)
		if err != nil {
			if errors.Is(err, kanji.ErrSetNotFound) {
				return srs.KanjiSetInfo{}, srs.ErrSourceNotFound
			}
			return srs.KanjiSetInfo{}, err
		}
		return srs.KanjiSetInfo{
			SetID:     resolved.SetID,
			LevelID:   resolved.LevelID,
			LevelCode: resolved.LevelCode,
			SetNumber: resolved.SetNumber,
			KanjiIDs:  resolved.KanjiIDs,
		}, nil
	})
	grammarTopicResolver := srs.GrammarTopicResolverFunc(func(ctx context.Context, topicID uuid.UUID) (srs.GrammarTopicInfo, error) {
		resolved, err := grammarService.ResolveTopicForSRS(ctx, topicID)
		if err != nil {
			if errors.Is(err, grammar.ErrTopicNotFound) {
				return srs.GrammarTopicInfo{}, srs.ErrSourceNotFound
			}
			return srs.GrammarTopicInfo{}, err
		}
		return srs.GrammarTopicInfo{
			TopicID:   resolved.TopicID,
			LevelID:   resolved.LevelID,
			LevelCode: resolved.LevelCode,
			PointIDs:  resolved.PointIDs,
		}, nil
	})
	srsScheduler := srs.NewScheduler()
	srsService := srs.NewServiceWithResolvers(tx, srsRepo, srsScheduler, activityService, levelAccess, kanjiSetResolver, grammarTopicResolver)
	notificationSecret := cfg.NotificationHMACSecret
	if notificationSecret == "" {
		notificationSecret = cfg.JWTSecretKey
	}
	notificationService := notification.NewService(notificationRepo, smtpMailer, cfg.AppBaseURL, notificationSecret)

	// MIDDLEWARE
	authMiddleware := middleware.New(cfg, pool)

	// HANDLERS
	authHandler := auth.NewHandler(authService, bodyValidator, authMiddleware)
	courseHandler := course.NewHandler(courseService, authMiddleware)
	questionHandler := question.NewHandler(questionService, authMiddleware)
	userHandler := user.NewHandler(pool, userService, authMiddleware)
	speechService := speech.NewService(cfg)
	speechHandler := speech.NewHandlerWithService(speechService, courseRepo, authMiddleware)
	speakingService := speaking.NewService(tx, speakingRepo, activityService, speechService, levelAccess, storage, cfg.SpeakingDailyQuota, cfg.SpeakingMaxDurationSec)
	kotobaHandler := kotoba.NewHandler(kotobaService, authMiddleware)
	kanjiHandler := kanji.NewHandler(kanjiService, authMiddleware)
	grammarHandler := grammar.NewHandler(grammarService, authMiddleware)
	readingHandler := reading.NewHandler(readingService, authMiddleware)
	generator := contentAI(cfg, pool)
	aiJobs := ai.NewJobQueue(pool, cfg.AIPerMinute)
	if generator != nil {
		generator.Jobs = aiJobs
	}
	if cfg.AIQuestionEnabled {
		questionHandler.ConfigureAI(generator)
	}
	if cfg.AIKotobaEnabled {
		kotobaHandler.ConfigureAI(generator)
	}
	if cfg.AIReadingEnabled {
		readingHandler.ConfigureAI(generator)
	}
	listeningHandler := listening.NewHandler(listeningService, authMiddleware)
	if cfg.AIGrammarEnabled {
		grammarHandler.ConfigureAI(generator)
	}
	if cfg.AIListeningEnabled {
		listeningHandler.ConfigureAI(generator)
	}
	if cfg.AIKanjiEnabled {
		kanjiHandler.ConfigureAI(generator)
	}
	jlptHandler := jlpt.NewHandler(jlptService, authMiddleware)
	if cfg.AIJLPTEnabled {
		jlptHandler.ConfigureAI(generator)
	}
	speakingHandler := speaking.NewHandler(speakingService, authMiddleware)
	activityHandler := activity.NewHandler(activityService, authMiddleware)
	srsHandler := srs.NewHandler(srsService, authMiddleware)
	notificationHandler := notification.NewHandler(notificationService)

	// FIBER APP
	app := fiber.New(fiber.Config{
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  30 * time.Second,
		ErrorHandler: func(c fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			msg := "terjadi kesalahan pada server"
			var fiberErr *fiber.Error
			if errors.As(err, &fiberErr) {
				code = fiberErr.Code
				if code < 500 && fiberErr.Message != "" {
					msg = fiberErr.Message
				}
			}
			if code >= 500 {
				slog.Error("unhandled http error", "method", c.Method(), "path", c.Path(), "status", code, "error", err)
			}
			return c.Status(code).JSON(utils.ErrorRes{Success: false, Error: msg})
		},
	})
	app.Use(recovermw.New(recovermw.Config{
		EnableStackTrace: true,
	}))
	app.Use(logger.New())
	app.Get("/swagger/*", swaggo.HandlerDefault)

	authHandler.RegisterRoutes(app)
	courseHandler.RegisterRoutes(app)
	if cfg.CourseActivityEditorEnabled {
		course.RegisterActivities(app, pool, tx, authMiddleware)
	}
	if cfg.LearningPathEnabled {
		srs.RegisterActivityEnrollment(app, tx, authMiddleware)
		course.RegisterPath(app, courseService, pool, tx, authMiddleware)
	}
	questionHandler.RegisterRoutes(app)
	userHandler.RegisterRoutes(app)
	speechHandler.RegisterRoutes(app)
	if cfg.LearningAccessEnforced {
		learningaccess.Register(app, authMiddleware, pool)
	}
	kotobaHandler.RegisterRoutes(app)
	kanjiHandler.RegisterRoutes(app)
	grammarHandler.RegisterRoutes(app)
	readingHandler.RegisterRoutes(app)
	listeningHandler.RegisterRoutes(app)
	jlptHandler.RegisterRoutes(app)
	jlptHandler.RegisterMistakeRoutes(app, jlptMistakesService)
	jlptHandler.RegisterPlacementRoutes(app, jlptPlacementService)
	ai.RegisterAdmin(app, authMiddleware, generator, aiJobs)
	speakingHandler.RegisterRoutes(app)
	activityHandler.RegisterRoutes(app)
	activity.RegisterHistory(app, pool, authMiddleware)
	srsHandler.RegisterRoutes(app)
	notificationHandler.RegisterRoutes(app)
	activity.RegisterXPSummary(app, activityService, pool, authMiddleware)
	achievementService := achievement.NewServiceWithTx(tx, achievement.NewRepository(pool))
	achievement.NewHandler(achievementService, authMiddleware).RegisterRoutes(app)
	leagueService := league.NewService(tx, league.NewRepository(pool))
	league.RegisterRoutes(app, leagueService, authMiddleware)
	certificateService := certificate.NewService(tx, certificate.NewRepository(pool), cfg.AppBaseURL)
	certificateService.ConfigureIssuance(cfg.CertificateIssuance, storage, cfg.CertificateBucket)
	certificate.NewHandler(certificateService, authMiddleware).RegisterRoutes(app)

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	slog.Info("server starting", "port", cfg.Port)
	if err := runServer(signalCtx, serverLifecycle{
		shutdownTimeout: cfg.ShutdownTimeout,
		start: func() error {
			return app.Listen(cfg.Port)
		},
		shutdown: app.ShutdownWithContext,
		runWorkers: []func(context.Context){
			kotobaService.RunCleanup,
			notificationService.RunWorker,
			achievementService.RunWorker,
			leagueService.RunWorker,
			certificateService.RunWorker,
			aiJobs.Run,
		},
		closeDB: pool.Close,
	}); err != nil {
		slog.Error("server exited with error", "error", err)
		os.Exit(1)
	}
	slog.Info("graceful shutdown complete")
}

const (
	defaultShutdownTimeout    = 10 * time.Second
	workerPanicRestartBackoff = 5 * time.Second
)

type serverLifecycle struct {
	shutdownTimeout   time.Duration
	workerRestartWait time.Duration
	start             func() error
	shutdown          func(context.Context) error
	runWorkers        []func(context.Context)
	closeDB           func()
}

func runServer(ctx context.Context, lc serverLifecycle) error {
	timeout := lc.shutdownTimeout
	if timeout <= 0 {
		timeout = defaultShutdownTimeout
	}
	restartWait := lc.workerRestartWait
	if restartWait <= 0 {
		restartWait = workerPanicRestartBackoff
	}

	workerCtx, stopWorkers := context.WithCancel(context.Background())
	workersDone := make(chan struct{})
	var wg sync.WaitGroup
	for i, worker := range lc.runWorkers {
		if worker == nil {
			continue
		}
		wg.Add(1)
		idx := i
		w := worker
		go func() {
			defer wg.Done()
			for {
				panicked := false
				func() {
					defer func() {
						if r := recover(); r != nil {
							panicked = true
							slog.Error("background worker panicked",
								"worker_index", idx,
								"panic", r,
								"stack", string(debug.Stack()),
							)
						}
					}()
					w(workerCtx)
				}()
				if !panicked || workerCtx.Err() != nil {
					return
				}
				timer := time.NewTimer(restartWait)
				select {
				case <-workerCtx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(workersDone)
	}()

	serverErrCh := make(chan error, 1)
	go func() {
		serverErrCh <- lc.start()
		close(serverErrCh)
	}()

	var shutdownErr error
	select {
	case err := <-serverErrCh:
		if err != nil {
			shutdownErr = errors.Join(shutdownErr, err)
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		stopWorkers()
		if err := waitForWorker(shutdownCtx, workersDone); err != nil {
			shutdownErr = errors.Join(shutdownErr, err)
		}
		if lc.closeDB != nil {
			lc.closeDB()
		}
		return shutdownErr

	case <-ctx.Done():
		slog.Info("shutdown signal received; starting graceful shutdown", "timeout", timeout)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		if lc.shutdown != nil {
			if err := lc.shutdown(shutdownCtx); err != nil {
				slog.Error("HTTP server shutdown error", "error", err)
				shutdownErr = errors.Join(shutdownErr, err)
			} else {
				slog.Info("HTTP server stopped cleanly")
			}
		}

		select {
		case err := <-serverErrCh:
			if err != nil {
				shutdownErr = errors.Join(shutdownErr, err)
			}
		case <-shutdownCtx.Done():
			shutdownErr = errors.Join(shutdownErr, fmt.Errorf("waiting for server exit: %w", shutdownCtx.Err()))
		}

		stopWorkers()
		if err := waitForWorker(shutdownCtx, workersDone); err != nil {
			slog.Error("background workers shutdown error", "error", err)
			shutdownErr = errors.Join(shutdownErr, err)
		} else {
			slog.Info("background workers stopped cleanly")
		}

		if lc.closeDB != nil {
			lc.closeDB()
			slog.Info("database connection pool closed")
		}

		return shutdownErr
	}
}

func waitForWorker(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for background worker: %w", ctx.Err())
	}
}
