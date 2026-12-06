package grammar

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

type testAuth struct {
	userID uuid.UUID
	role   string
}

func (a testAuth) AuthMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Get("Authorization") == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(utils.ErrorRes{Success: false, Error: "pengguna tidak terautentikasi"})
		}
		c.Locals(utils.UserIDKey, a.userID)
		return c.Next()
	}
}
func (a testAuth) RequireRole(required string) fiber.Handler {
	return func(c fiber.Ctx) error {
		if a.role != required {
			return c.Status(fiber.StatusForbidden).JSON(utils.ErrorRes{Success: false, Error: "akses ditolak"})
		}
		return c.Next()
	}
}
func (a testAuth) InvalidateSession(uuid.UUID) {}
func (a testAuth) InvalidateUser(uuid.UUID)    {}

type serviceStub struct {
	Service
	topics       []TopicSummary
	topicDetail  TopicDetail
	points       []PointSummary
	pointsMeta   utils.PaginationMeta
	pointDetail  PointDetail
	adminTopics  []AdminTopic
	adminTopic   AdminTopic
	adminPoints  []AdminPointSummary
	adminPoint   AdminPointDetail
	meta         utils.PaginationMeta
	err          error
}

func (s *serviceStub) ListStudentTopics(context.Context, uuid.UUID, TopicFilter) ([]TopicSummary, error) {
	return s.topics, s.err
}
func (s *serviceStub) GetStudentTopic(context.Context, uuid.UUID, uuid.UUID) (TopicDetail, error) {
	return s.topicDetail, s.err
}
func (s *serviceStub) ListStudentPoints(context.Context, PointFilter) ([]PointSummary, utils.PaginationMeta, error) {
	return s.points, s.pointsMeta, s.err
}
func (s *serviceStub) GetStudentPoint(context.Context, uuid.UUID, uuid.UUID) (PointDetail, error) {
	return s.pointDetail, s.err
}
func (s *serviceStub) ListAdminTopics(context.Context, TopicFilter) ([]AdminTopic, utils.PaginationMeta, error) {
	return s.adminTopics, s.meta, s.err
}
func (s *serviceStub) GetAdminTopic(context.Context, uuid.UUID) (AdminTopic, error) {
	return s.adminTopic, s.err
}
func (s *serviceStub) CreateTopic(context.Context, TopicInput) (AdminTopic, error) {
	return s.adminTopic, s.err
}
func (s *serviceStub) UpdateTopic(context.Context, uuid.UUID, TopicInput) (AdminTopic, error) {
	return s.adminTopic, s.err
}
func (s *serviceStub) DeleteTopic(context.Context, uuid.UUID) error { return s.err }
func (s *serviceStub) ListAdminPoints(context.Context, PointFilter) ([]AdminPointSummary, utils.PaginationMeta, error) {
	return s.adminPoints, s.meta, s.err
}
func (s *serviceStub) GetAdminPoint(context.Context, uuid.UUID) (AdminPointDetail, error) {
	return s.adminPoint, s.err
}
func (s *serviceStub) CreatePoint(context.Context, PointInput) (AdminPointDetail, error) {
	return s.adminPoint, s.err
}
func (s *serviceStub) UpdatePoint(context.Context, uuid.UUID, PointInput) (AdminPointDetail, error) {
	return s.adminPoint, s.err
}
func (s *serviceStub) DeletePoint(context.Context, uuid.UUID) error { return s.err }

func TestGrammarHandlerRoutes(t *testing.T) {
	userID := uuid.New()
	topicID := uuid.New()
	pointID := uuid.New()

	setupApp := func(svc Service, role string) *fiber.App {
		app := fiber.New()
		NewHandler(svc, testAuth{userID: userID, role: role}).RegisterRoutes(app)
		return app
	}

	t.Run("student routes require auth and return expected statuses", func(t *testing.T) {
		stub := &serviceStub{
			topics:      []TopicSummary{{ID: topicID, Title: "Bab 1", Level: "N5", PointCount: 3}},
			topicDetail: TopicDetail{TopicSummary: TopicSummary{ID: topicID, Title: "Bab 1", Level: "N5"}, Points: []PointSummary{}},
			points:      []PointSummary{{ID: pointID, TopicID: topicID, Pattern: "〜てもいい", MeaningShort: "Boleh", Formula: []string{"Vて+もいい"}}},
			pointsMeta:  utils.PaginationMeta{Page: 1, Limit: 10, Total: 1, TotalPages: 1},
			pointDetail: PointDetail{ID: pointID, TopicID: topicID, Pattern: "〜てもいい", MeaningShort: "Boleh", Formula: []string{}, Examples: []GrammarExample{}, RelatedPoints: []RelatedPointSummary{}},
		}
		app := setupApp(stub, "User")

		resUnauth, _ := app.Test(httptest.NewRequest("GET", "/api/v1/grammar/topics", nil))
		if resUnauth.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("unauth status=%d; want 401", resUnauth.StatusCode)
		}

		for _, path := range []string{
			"/api/v1/grammar/topics?level=N5",
			"/api/v1/grammar/topics/" + topicID.String(),
			"/api/v1/grammar/points?level=N5&topic_id=" + topicID.String(),
			"/api/v1/grammar/points/" + pointID.String(),
		} {
			req := httptest.NewRequest("GET", path, nil)
			req.Header.Set("Authorization", "Bearer tok")
			res, err := app.Test(req)
			if err != nil || res.StatusCode != fiber.StatusOK {
				t.Fatalf("GET %s: status=%d err=%v; want 200", path, res.StatusCode, err)
			}
		}

		// Invalid topic_id query returns 400
		reqBadQ := httptest.NewRequest("GET", "/api/v1/grammar/points?topic_id=invalid", nil)
		reqBadQ.Header.Set("Authorization", "Bearer tok")
		resBadQ, _ := app.Test(reqBadQ)
		if resBadQ.StatusCode != fiber.StatusBadRequest {
			t.Fatalf("bad topic_id status=%d; want 400", resBadQ.StatusCode)
		}
	})

	t.Run("admin routes enforce role and support CRUD + 409 conflict", func(t *testing.T) {
		appUser := setupApp(&serviceStub{}, "User")
		reqDenied := httptest.NewRequest("GET", "/api/v1/admin/grammar/topics", nil)
		reqDenied.Header.Set("Authorization", "Bearer tok")
		resDenied, _ := appUser.Test(reqDenied)
		if resDenied.StatusCode != fiber.StatusForbidden {
			t.Fatalf("non-admin status=%d; want 403", resDenied.StatusCode)
		}

		stub := &serviceStub{
			adminTopic: AdminTopic{ID: topicID, Title: "Bab 1", Level: "N5", Version: 1},
			adminPoint: AdminPointDetail{AdminPointSummary: AdminPointSummary{ID: pointID, TopicID: topicID, Pattern: "〜てもいい", Version: 1}},
		}
		appAdmin := setupApp(stub, "Admin")

		topicBody, _ := json.Marshal(TopicInput{Title: "Bab 1", Level: "N5", OrderIndex: 1})
		reqCreateTopic := httptest.NewRequest("POST", "/api/v1/admin/grammar/topics", bytes.NewReader(topicBody))
		reqCreateTopic.Header.Set("Authorization", "Bearer tok")
		reqCreateTopic.Header.Set("Content-Type", "application/json")
		resCreateTopic, _ := appAdmin.Test(reqCreateTopic)
		if resCreateTopic.StatusCode != fiber.StatusCreated {
			t.Fatalf("create topic status=%d; want 201", resCreateTopic.StatusCode)
		}

		pointBody, _ := json.Marshal(PointInput{TopicID: topicID, Pattern: "〜てもいい", MeaningShort: "Boleh", OrderIndex: 1})
		reqCreatePoint := httptest.NewRequest("POST", "/api/v1/admin/grammar/points", bytes.NewReader(pointBody))
		reqCreatePoint.Header.Set("Authorization", "Bearer tok")
		reqCreatePoint.Header.Set("Content-Type", "application/json")
		resCreatePoint, _ := appAdmin.Test(reqCreatePoint)
		if resCreatePoint.StatusCode != fiber.StatusCreated {
			t.Fatalf("create point status=%d; want 201", resCreatePoint.StatusCode)
		}

		// Conflict -> 409
		appConflict := setupApp(&serviceStub{err: ErrConflict}, "Admin")
		putBody, _ := json.Marshal(PointInput{TopicID: topicID, Pattern: "〜てもいい", MeaningShort: "Boleh", OrderIndex: 1, Version: 1})
		reqConflict := httptest.NewRequest("PUT", "/api/v1/admin/grammar/points/"+pointID.String(), bytes.NewReader(putBody))
		reqConflict.Header.Set("Authorization", "Bearer tok")
		reqConflict.Header.Set("Content-Type", "application/json")
		resConflict, _ := appConflict.Test(reqConflict)
		if resConflict.StatusCode != fiber.StatusConflict {
			t.Fatalf("conflict status=%d; want 409", resConflict.StatusCode)
		}

		// Delete -> 200
		reqDel := httptest.NewRequest("DELETE", "/api/v1/admin/grammar/topics/"+topicID.String(), nil)
		reqDel.Header.Set("Authorization", "Bearer tok")
		resDel, _ := appAdmin.Test(reqDel)
		if resDel.StatusCode != fiber.StatusOK {
			t.Fatalf("delete topic status=%d; want 200", resDel.StatusCode)
		}
	})
}
