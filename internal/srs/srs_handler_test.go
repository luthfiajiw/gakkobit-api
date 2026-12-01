package srs

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type testAuth struct{ userID uuid.UUID }

func (a testAuth) AuthMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Get("Authorization") == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: "pengguna tidak terautentikasi"})
		}
		c.Locals(utils.UserIDKey, a.userID)
		return c.Next()
	}
}
func (a testAuth) RequireRole(string) fiber.Handler { return func(c fiber.Ctx) error { return c.Next() } }
func (a testAuth) InvalidateSession(uuid.UUID)      {}
func (a testAuth) InvalidateUser(uuid.UUID)         {}

type serviceStub struct {
	Service
	summary      Summary
	session      SessionData
	stats        StatsData
	statsErr     error
	reviewData   SubmitReviewData
	reviewErr    error
	topicStatus  TopicEnrollmentStatus
	enrollErr    error
	topicStatErr error
	resetErr     error
}

func (s *serviceStub) GetSummary(context.Context, uuid.UUID) (Summary, error) {
	return s.summary, nil
}
func (s *serviceStub) GetSession(context.Context, uuid.UUID) (SessionData, error) {
	return s.session, nil
}
func (s *serviceStub) GetStats(context.Context, uuid.UUID) (StatsData, error) {
	return s.stats, s.statsErr
}
func (s *serviceStub) SubmitReview(context.Context, uuid.UUID, SubmitReviewRequest) (SubmitReviewData, error) {
	return s.reviewData, s.reviewErr
}
func (s *serviceStub) GetTopicStatus(context.Context, uuid.UUID, uuid.UUID) (TopicEnrollmentStatus, error) {
	return s.topicStatus, s.topicStatErr
}
func (s *serviceStub) EnrollTopic(context.Context, uuid.UUID, uuid.UUID) (TopicEnrollmentStatus, error) {
	return s.topicStatus, s.enrollErr
}
func (s *serviceStub) ResetTopic(context.Context, uuid.UUID, uuid.UUID) error {
	return s.resetErr
}

func TestSRSHandlerRoutes(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	vocabID := uuid.New()

	setupApp := func(svc Service) *fiber.App {
		app := fiber.New()
		NewHandler(svc, testAuth{userID: userID}).RegisterRoutes(app)
		return app
	}

	t.Run("unauthorized summary returns 401", func(t *testing.T) {
		app := setupApp(&serviceStub{})
		res, err := app.Test(httptest.NewRequest("GET", "/api/v1/srs/summary", nil))
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("status=%d; want 401", res.StatusCode)
		}
	})

	t.Run("enroll returns 403 when level access is denied", func(t *testing.T) {
		app := setupApp(&serviceStub{enrollErr: ErrLevelAccessRequired})
		req := httptest.NewRequest("POST", "/api/v1/srs/topics/"+topicID.String()+"/enroll", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusForbidden {
			t.Fatalf("status=%d; want 403", res.StatusCode)
		}
	})

	t.Run("invalid topic uuid returns 400", func(t *testing.T) {
		app := setupApp(&serviceStub{})
		req := httptest.NewRequest("GET", "/api/v1/srs/topics/not-a-uuid/status", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusBadRequest {
			t.Fatalf("status=%d; want 400", res.StatusCode)
		}
	})

	t.Run("submit review maps suspended card to 409", func(t *testing.T) {
		app := setupApp(&serviceStub{reviewErr: ErrCardSuspended})
		body, _ := json.Marshal(SubmitReviewRequest{
			VocabularyID:   vocabID,
			Rating:         RatingGood,
			DurationMs:     1200,
			IdempotencyKey: "k-1",
		})
		req := httptest.NewRequest("POST", "/api/v1/srs/reviews", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusConflict {
			t.Fatalf("status=%d; want 409", res.StatusCode)
		}
	})

	t.Run("reset topic returns 200 success message", func(t *testing.T) {
		app := setupApp(&serviceStub{})
		req := httptest.NewRequest("DELETE", "/api/v1/srs/topics/"+topicID.String(), nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d; want 200", res.StatusCode)
		}
		var out utils.SuccessRes
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success {
			t.Fatalf("expected success true, got %+v", out)
		}
	})

	t.Run("stats returns 401 unauthorized and 200 with mastery and accuracy", func(t *testing.T) {
		stub := &serviceStub{
			stats: StatsData{
				MasteryByLevel: []LevelMastery{
					{LevelCode: "N5", TotalVocab: 50, EnrolledVocab: 20, LearningVocab: 8, MasteredVocab: 5},
					{LevelCode: "N4"},
					{LevelCode: "N3"},
					{LevelCode: "N2"},
					{LevelCode: "N1"},
				},
				Accuracy30d: Accuracy30d{TotalReviews: 10, CorrectReviews: 9, AccuracyPercent: 90.0},
			},
		}
		app := setupApp(stub)

		resUnauth, err := app.Test(httptest.NewRequest("GET", "/api/v1/srs/stats", nil))
		if err != nil {
			t.Fatal(err)
		}
		if resUnauth.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("unauth status=%d; want 401", resUnauth.StatusCode)
		}

		req := httptest.NewRequest("GET", "/api/v1/srs/stats", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d; want 200", res.StatusCode)
		}
		var out StatsResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success || len(out.Data.MasteryByLevel) != 5 || out.Data.MasteryByLevel[0].MasteredVocab != 5 || out.Data.Accuracy30d.AccuracyPercent != 90.0 {
			t.Fatalf("unexpected stats response: %+v", out)
		}
	})
}
