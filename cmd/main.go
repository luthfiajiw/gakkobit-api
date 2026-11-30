package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"nihon-no-hikari-api/config"
	_ "nihon-no-hikari-api/docs"
	"nihon-no-hikari-api/internal/auth"
	"nihon-no-hikari-api/internal/course"
	"nihon-no-hikari-api/internal/kotoba"
	"nihon-no-hikari-api/internal/question"
	"nihon-no-hikari-api/internal/speech"
	"nihon-no-hikari-api/internal/user"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/mailer"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/supabasestorage"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/go-playground/validator/v10"
	swaggo "github.com/gofiber/contrib/v3/swaggo"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/logger"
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
		log.Fatalf("Can't load config: %v", err)
	}

	pool, err := db.NewPostgresPool(cfg.DBSource)
	if err != nil {
		log.Fatalf("Can't connect to database %v", err)
	}

	tx := db.NewTx(pool)

	// REPOSITORIES
	userRepo := user.NewRepository(pool)
	authRepo := auth.NewRepository(pool)
	courseRepo := course.NewRepository(pool)
	questionRepo := question.NewRepository(pool)
	kotobaRepo := kotoba.NewRepository(pool)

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
	courseService := course.NewService(tx, courseRepo, questionRepo)
	questionService := question.NewService(tx, questionRepo)
	storage := supabasestorage.New(cfg.SupabaseURL, cfg.SupabaseServiceKey, nil)
	kotobaService := kotoba.NewService(tx, kotobaRepo, storage, cfg.KotobaCoverBucket, cfg.KotobaAudioBucket)

	// MIDDLEWARE
	authMiddleware := middleware.New(cfg, pool)

	// HANDLERS
	authHandler := auth.NewHandler(authService, bodyValidator, authMiddleware)
	courseHandler := course.NewHandler(courseService, authMiddleware)
	questionHandler := question.NewHandler(questionService, authMiddleware)
	userHandler := user.NewHandler(pool, userService, authMiddleware)
	speechHandler := speech.NewHandler(cfg, courseRepo, authMiddleware)
	kotobaHandler := kotoba.NewHandler(kotobaService, authMiddleware)

	// FIBER APP
	app := fiber.New(fiber.Config{
		ReadTimeout: 10 * time.Second,
		IdleTimeout: 30 * time.Second,
	})
	app.Use(logger.New())
	app.Get("/swagger/*", swaggo.HandlerDefault)

	authHandler.RegisterRoutes(app)
	courseHandler.RegisterRoutes(app)
	questionHandler.RegisterRoutes(app)
	userHandler.RegisterRoutes(app)
	speechHandler.RegisterRoutes(app)
	kotobaHandler.RegisterRoutes(app)

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	log.Printf("Server starting on port %s", cfg.Port)
	if err := runServer(signalCtx, serverLifecycle{
		shutdownTimeout: cfg.ShutdownTimeout,
		start: func() error {
			return app.Listen(cfg.Port)
		},
		shutdown:  app.ShutdownWithContext,
		runWorker: kotobaService.RunCleanup,
		closeDB:   pool.Close,
	}); err != nil {
		log.Fatalf("server exited with error: %v", err)
	}
	log.Printf("Graceful shutdown complete")
}

const defaultShutdownTimeout = 10 * time.Second

type serverLifecycle struct {
	shutdownTimeout time.Duration
	start           func() error
	shutdown        func(context.Context) error
	runWorker       func(context.Context)
	closeDB         func()
}

func runServer(ctx context.Context, lc serverLifecycle) error {
	timeout := lc.shutdownTimeout
	if timeout <= 0 {
		timeout = defaultShutdownTimeout
	}

	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan struct{})
	if lc.runWorker != nil {
		go func() {
			defer close(workerDone)
			lc.runWorker(workerCtx)
		}()
	} else {
		close(workerDone)
	}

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

		stopWorker()
		if err := waitForWorker(shutdownCtx, workerDone); err != nil {
			shutdownErr = errors.Join(shutdownErr, err)
		}
		if lc.closeDB != nil {
			lc.closeDB()
		}
		return shutdownErr

	case <-ctx.Done():
		log.Printf("Shutdown signal received; starting graceful shutdown (timeout=%s)", timeout)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		if lc.shutdown != nil {
			if err := lc.shutdown(shutdownCtx); err != nil {
				log.Printf("HTTP server shutdown error: %v", err)
				shutdownErr = errors.Join(shutdownErr, err)
			} else {
				log.Printf("HTTP server stopped cleanly")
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

		stopWorker()
		if err := waitForWorker(shutdownCtx, workerDone); err != nil {
			log.Printf("Background cleanup worker shutdown error: %v", err)
			shutdownErr = errors.Join(shutdownErr, err)
		} else {
			log.Printf("Background cleanup worker stopped cleanly")
		}

		if lc.closeDB != nil {
			lc.closeDB()
			log.Printf("Database connection pool closed")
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
