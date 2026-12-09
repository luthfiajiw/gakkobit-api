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
	summary          Summary
	session          SessionData
	stats            StatsData
	statsErr         error
	reviewData       SubmitReviewData
	reviewErr        error
	topicStatus      TopicEnrollmentStatus
	enrollmentStatus EnrollmentStatus
	enrollErr        error
	topicStatErr     error
	resetErr         error
	lastReviewReq    SubmitReviewRequest
	lastEnrollReq    EnrollRequest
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
func (s *serviceStub) SubmitReview(_ context.Context, _ uuid.UUID, req SubmitReviewRequest) (SubmitReviewData, error) {
	s.lastReviewReq = req
	return s.reviewData, s.reviewErr
}
func (s *serviceStub) GetTopicStatus(context.Context, uuid.UUID, uuid.UUID) (TopicEnrollmentStatus, error) {
	return s.topicStatus, s.topicStatErr
}
func (s *serviceStub) Enroll(_ context.Context, _ uuid.UUID, req EnrollRequest) (EnrollmentStatus, error) {
	s.lastEnrollReq = req
	return s.enrollmentStatus, s.enrollErr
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

	t.Run("submit review and topic status map ErrLevelAccessRequired to 403", func(t *testing.T) {
		app := setupApp(&serviceStub{reviewErr: ErrLevelAccessRequired, topicStatErr: ErrLevelAccessRequired})
		body, _ := json.Marshal(SubmitReviewRequest{
			VocabularyID:   vocabID,
			Rating:         RatingGood,
			DurationMs:     1200,
			IdempotencyKey: "k-403",
		})
		req := httptest.NewRequest("POST", "/api/v1/srs/reviews", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusForbidden {
			t.Fatalf("submit review status=%d; want 403", res.StatusCode)
		}

		statusReq := httptest.NewRequest("GET", "/api/v1/srs/topics/"+topicID.String()+"/status", nil)
		statusReq.Header.Set("Authorization", "Bearer tok")
		statusRes, err := app.Test(statusReq)
		if err != nil {
			t.Fatal(err)
		}
		if statusRes.StatusCode != fiber.StatusForbidden {
			t.Fatalf("topic status=%d; want 403", statusRes.StatusCode)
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

	t.Run("generic enrollments endpoint handles 200, 400, 401, 403, 404, 501", func(t *testing.T) {
		body, _ := json.Marshal(EnrollRequest{
			SourceType: SourceTypeKotobaTopic,
			SourceID:   topicID,
		})

		// 401 unauthorized
		app := setupApp(&serviceStub{})
		resUnauth, err := app.Test(httptest.NewRequest("POST", "/api/v1/srs/enrollments", bytes.NewReader(body)))
		if err != nil {
			t.Fatal(err)
		}
		if resUnauth.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("unauth status=%d; want 401", resUnauth.StatusCode)
		}

		// 400 bad request
		appBad := setupApp(&serviceStub{enrollErr: ErrInvalidEnrollmentInput})
		reqBad := httptest.NewRequest("POST", "/api/v1/srs/enrollments", bytes.NewReader(body))
		reqBad.Header.Set("Authorization", "Bearer tok")
		reqBad.Header.Set("Content-Type", "application/json")
		resBad, err := appBad.Test(reqBad)
		if err != nil {
			t.Fatal(err)
		}
		if resBad.StatusCode != fiber.StatusBadRequest {
			t.Fatalf("bad status=%d; want 400", resBad.StatusCode)
		}

		// 403 forbidden
		appForbidden := setupApp(&serviceStub{enrollErr: ErrLevelAccessRequired})
		reqForbidden := httptest.NewRequest("POST", "/api/v1/srs/enrollments", bytes.NewReader(body))
		reqForbidden.Header.Set("Authorization", "Bearer tok")
		reqForbidden.Header.Set("Content-Type", "application/json")
		resForbidden, err := appForbidden.Test(reqForbidden)
		if err != nil {
			t.Fatal(err)
		}
		if resForbidden.StatusCode != fiber.StatusForbidden {
			t.Fatalf("forbidden status=%d; want 403", resForbidden.StatusCode)
		}

		// 404 not found
		appNotFound := setupApp(&serviceStub{enrollErr: ErrTopicNotFound})
		reqNotFound := httptest.NewRequest("POST", "/api/v1/srs/enrollments", bytes.NewReader(body))
		reqNotFound.Header.Set("Authorization", "Bearer tok")
		reqNotFound.Header.Set("Content-Type", "application/json")
		resNotFound, err := appNotFound.Test(reqNotFound)
		if err != nil {
			t.Fatal(err)
		}
		if resNotFound.StatusCode != fiber.StatusNotFound {
			t.Fatalf("not found status=%d; want 404", resNotFound.StatusCode)
		}

		// 501 not implemented for kanji_set / grammar_topic
		appUnimpl := setupApp(&serviceStub{enrollErr: ErrSourceTypeNotSupported})
		kanjiBody, _ := json.Marshal(EnrollRequest{SourceType: SourceTypeKanjiSet, SourceID: uuid.New()})
		reqUnimpl := httptest.NewRequest("POST", "/api/v1/srs/enrollments", bytes.NewReader(kanjiBody))
		reqUnimpl.Header.Set("Authorization", "Bearer tok")
		reqUnimpl.Header.Set("Content-Type", "application/json")
		resUnimpl, err := appUnimpl.Test(reqUnimpl)
		if err != nil {
			t.Fatal(err)
		}
		if resUnimpl.StatusCode != fiber.StatusNotImplemented {
			t.Fatalf("unimpl status=%d; want 501", resUnimpl.StatusCode)
		}

		// 200 success
		stub := &serviceStub{
			enrollmentStatus: EnrollmentStatus{
				SourceType: SourceTypeKotobaTopic,
				SourceID:   topicID,
				Enrolled:   true,
				TotalCards: 12,
				NewCards:   12,
			},
		}
		appOK := setupApp(stub)
		reqOK := httptest.NewRequest("POST", "/api/v1/srs/enrollments", bytes.NewReader(body))
		reqOK.Header.Set("Authorization", "Bearer tok")
		reqOK.Header.Set("Content-Type", "application/json")
		resOK, err := appOK.Test(reqOK)
		if err != nil {
			t.Fatal(err)
		}
		if resOK.StatusCode != fiber.StatusOK {
			t.Fatalf("ok status=%d; want 200", resOK.StatusCode)
		}
		var out EnrollmentResponse
		if err := json.NewDecoder(resOK.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success || out.Data.SourceType != SourceTypeKotobaTopic || out.Data.SourceID != topicID || !out.Data.Enrolled || out.Data.TotalCards != 12 {
			t.Fatalf("unexpected enroll response: %+v", out)
		}
	})

	t.Run("session response exposes item_type and legacy vocabulary fields", func(t *testing.T) {
		stub := &serviceStub{
			session: SessionData{
				Cards: []SessionCard{
					{
						ItemType:     ItemTypeVocabulary,
						ItemID:       vocabID,
						SourceType:   SourceTypeKotobaTopic,
						SourceID:     topicID,
						VocabularyID: vocabID,
						TopicID:      topicID,
						TopicTitle:   "Salam",
						Level:        "N5",
						Kanji:        "水",
						Hiragana:     "みず",
						Furigana:     []Furigana{},
						Romaji:       "mizu",
						Translation:  "air",
					},
				},
				SessionTotal: 1,
			},
		}
		app := setupApp(stub)
		req := httptest.NewRequest("GET", "/api/v1/srs/session", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d; want 200", res.StatusCode)
		}
		var out SessionResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success || len(out.Data.Cards) != 1 || out.Data.Cards[0].ItemType != ItemTypeVocabulary || out.Data.Cards[0].ItemID != vocabID || out.Data.Cards[0].VocabularyID != vocabID {
			t.Fatalf("unexpected session response: %+v", out)
		}
	})

	t.Run("session response includes kanji_card payload for kanji items", func(t *testing.T) {
		kanjiID := uuid.New()
		setID := uuid.New()
		stub := &serviceStub{
			session: SessionData{
				Cards: []SessionCard{
					{
						ItemType:   ItemTypeKanji,
						ItemID:     kanjiID,
						SourceType: SourceTypeKanjiSet,
						SourceID:   setID,
						Level:      "N5",
						Furigana:   []Furigana{},
						KanjiCard: &KanjiSessionCard{
							Character:   "水",
							MeaningsID:  []string{"air"},
							Onyomi:      []string{"スイ"},
							Kunyomi:     []string{"みず"},
							StrokeCount: 4,
							Level:       "N5",
							Examples:    []KanjiCardExample{{Word: "水", Reading: "みず", MeaningID: "air"}},
						},
					},
				},
				SessionTotal: 1,
			},
		}
		app := setupApp(stub)
		req := httptest.NewRequest("GET", "/api/v1/srs/session", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := app.Test(req)
		if err != nil || res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d err=%v; want 200", res.StatusCode, err)
		}
		var out SessionResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success || len(out.Data.Cards) != 1 || out.Data.Cards[0].ItemType != ItemTypeKanji || out.Data.Cards[0].KanjiCard == nil || out.Data.Cards[0].KanjiCard.Character != "水" {
			t.Fatalf("unexpected kanji session response: %+v", out)
		}
	})

	t.Run("session response includes grammar_card payload for grammar items", func(t *testing.T) {
		pointID := uuid.New()
		gTopicID := uuid.New()
		stub := &serviceStub{
			session: SessionData{
				Cards: []SessionCard{
					{
						ItemType:   ItemTypeGrammar,
						ItemID:     pointID,
						SourceType: SourceTypeGrammarTopic,
						SourceID:   gTopicID,
						TopicTitle: "Izin",
						Level:      "N5",
						Furigana:   []Furigana{},
						GrammarCard: &GrammarSessionCard{
							Pattern:           "〜てもいい",
							MeaningShort:      "Boleh melakukan ...",
							Formula:           []string{"KK bentuk て + もいい"},
							Level:             "N5",
							TopicTitle:        "Izin",
							ClozeSentence:     "ここで食べ（　　　）です。",
							ExampleJapanese:   "ここで食べてもいいです。",
							ExampleFurigana:   []Furigana{{Text: "ここで食べてもいいです。"}},
							ExampleIndonesian: "Boleh makan di sini.",
						},
					},
				},
				SessionTotal: 1,
			},
		}
		app := setupApp(stub)
		req := httptest.NewRequest("GET", "/api/v1/srs/session", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := app.Test(req)
		if err != nil || res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d err=%v; want 200", res.StatusCode, err)
		}
		var out SessionResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success || len(out.Data.Cards) != 1 || out.Data.Cards[0].ItemType != ItemTypeGrammar || out.Data.Cards[0].GrammarCard == nil || out.Data.Cards[0].GrammarCard.ClozeSentence != "ここで食べ（　　　）です。" {
			t.Fatalf("unexpected grammar session response: %+v", out)
		}
	})
}
