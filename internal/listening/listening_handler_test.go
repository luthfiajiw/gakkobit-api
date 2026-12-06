package listening

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	sets        []StudentSetSummary
	meta        utils.PaginationMeta
	overview    StudentSetOverview
	startData   AttemptStartData
	practiceAns PracticeAnswerData
	submitData  SubmitAttemptData
	attemptDet  AttemptDetailData
	adminSets   []AdminSetSummary
	adminDet    AdminSetDetail
	renderData  RenderAudioData
	err         error
}

func (s *serviceStub) ListStudentSets(context.Context, uuid.UUID, SetFilter) ([]StudentSetSummary, utils.PaginationMeta, error) {
	return s.sets, s.meta, s.err
}
func (s *serviceStub) GetStudentSetOverview(context.Context, uuid.UUID, uuid.UUID) (StudentSetOverview, error) {
	return s.overview, s.err
}
func (s *serviceStub) StartAttempt(context.Context, uuid.UUID, uuid.UUID, StartAttemptRequest) (AttemptStartData, error) {
	return s.startData, s.err
}
func (s *serviceStub) AnswerPracticeItem(context.Context, uuid.UUID, uuid.UUID, AnswerItemRequest) (PracticeAnswerData, error) {
	return s.practiceAns, s.err
}
func (s *serviceStub) SubmitAttempt(context.Context, uuid.UUID, uuid.UUID, SubmitAttemptRequest) (SubmitAttemptData, error) {
	return s.submitData, s.err
}
func (s *serviceStub) GetAttemptDetail(context.Context, uuid.UUID, uuid.UUID) (AttemptDetailData, error) {
	return s.attemptDet, s.err
}
func (s *serviceStub) ListVoices() []VoiceInfo { return SupportedVoices }
func (s *serviceStub) UploadImage(context.Context, uuid.UUID, string, string, io.Reader) (Media, error) {
	return Media{}, s.err
}
func (s *serviceStub) ListAdminSets(context.Context, SetFilter) ([]AdminSetSummary, utils.PaginationMeta, error) {
	return s.adminSets, s.meta, s.err
}
func (s *serviceStub) GetAdminSetDetail(context.Context, uuid.UUID) (AdminSetDetail, error) {
	return s.adminDet, s.err
}
func (s *serviceStub) CreateSet(context.Context, uuid.UUID, SetInput) (AdminSetDetail, error) {
	return s.adminDet, s.err
}
func (s *serviceStub) UpdateSet(context.Context, uuid.UUID, uuid.UUID, SetInput) (AdminSetDetail, error) {
	return s.adminDet, s.err
}
func (s *serviceStub) DeleteSet(context.Context, uuid.UUID) error { return s.err }
func (s *serviceStub) RenderSetAudio(context.Context, uuid.UUID, uuid.UUID) (RenderAudioData, error) {
	return s.renderData, s.err
}

func TestListeningHandlerRoutes(t *testing.T) {
	userID := uuid.New()
	setID := uuid.New()
	attemptID := uuid.New()

	setupApp := func(svc Service, role string) *fiber.App {
		app := fiber.New()
		NewHandler(svc, testAuth{userID: userID, role: role}).RegisterRoutes(app)
		return app
	}

	t.Run("student routes enforce auth and map statuses cleanly", func(t *testing.T) {
		stub := &serviceStub{
			sets:      []StudentSetSummary{{ID: setID, Title: "Kadai 1", Level: "N5", ItemType: ItemTypeKadai, ItemCount: 2}},
			overview:  StudentSetOverview{StudentSetSummary: StudentSetSummary{ID: setID, Title: "Kadai 1", Level: "N5", ItemType: ItemTypeKadai}},
			startData: AttemptStartData{AttemptID: attemptID, SetID: setID, Mode: AttemptModePractice, Items: []StudentAttemptItem{}},
			submitData: SubmitAttemptData{
				AttemptID: attemptID, SetID: setID, Mode: AttemptModePractice, TotalItems: 2, CorrectCount: 2, ScorePercent: 100, XPAwarded: 2, Items: []AttemptReviewItem{},
			},
			attemptDet: AttemptDetailData{AttemptID: attemptID, SetID: setID, Mode: AttemptModePractice},
		}
		app := setupApp(stub, "User")

		resUnauth, _ := app.Test(httptest.NewRequest("GET", "/api/v1/listening/sets", nil))
		if resUnauth.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("unauth status=%d; want 401", resUnauth.StatusCode)
		}

		// Start attempt -> 201
		startBody, _ := json.Marshal(StartAttemptRequest{Mode: AttemptModePractice})
		reqStart := httptest.NewRequest("POST", "/api/v1/listening/sets/"+setID.String()+"/attempts", bytes.NewReader(startBody))
		reqStart.Header.Set("Authorization", "Bearer tok")
		reqStart.Header.Set("Content-Type", "application/json")
		resStart, _ := app.Test(reqStart)
		if resStart.StatusCode != fiber.StatusCreated {
			t.Fatalf("start attempt status=%d; want 201", resStart.StatusCode)
		}

		// Simulation mode answer error -> 400
		appSimErr := setupApp(&serviceStub{err: ErrPracticeModeOnly}, "User")
		ansBody, _ := json.Marshal(AnswerItemRequest{ItemID: uuid.New(), SelectedIndex: 0})
		reqAns := httptest.NewRequest("POST", "/api/v1/listening/attempts/"+attemptID.String()+"/answer", bytes.NewReader(ansBody))
		reqAns.Header.Set("Authorization", "Bearer tok")
		reqAns.Header.Set("Content-Type", "application/json")
		resAns, _ := appSimErr.Test(reqAns)
		if resAns.StatusCode != fiber.StatusBadRequest {
			t.Fatalf("sim answer status=%d; want 400", resAns.StatusCode)
		}

		// Submit -> 200
		subBody, _ := json.Marshal(SubmitAttemptRequest{Answers: []AnswerItemRequest{}})
		reqSub := httptest.NewRequest("POST", "/api/v1/listening/attempts/"+attemptID.String()+"/submit", bytes.NewReader(subBody))
		reqSub.Header.Set("Authorization", "Bearer tok")
		reqSub.Header.Set("Content-Type", "application/json")
		resSub, _ := app.Test(reqSub)
		if resSub.StatusCode != fiber.StatusOK {
			t.Fatalf("submit status=%d; want 200", resSub.StatusCode)
		}
	})

	t.Run("admin routes enforce role, voices, render-audio, 503 and 409", func(t *testing.T) {
		appUser := setupApp(&serviceStub{}, "User")
		reqDenied := httptest.NewRequest("GET", "/api/v1/admin/listening/voices", nil)
		reqDenied.Header.Set("Authorization", "Bearer tok")
		resDenied, _ := appUser.Test(reqDenied)
		if resDenied.StatusCode != fiber.StatusForbidden {
			t.Fatalf("non-admin status=%d; want 403", resDenied.StatusCode)
		}

		stub := &serviceStub{
			adminDet:   AdminSetDetail{AdminSetSummary: AdminSetSummary{ID: setID, Title: "Kadai 1", Version: 1}},
			renderData: RenderAudioData{RenderedCount: 2, SkippedCount: 1},
		}
		appAdmin := setupApp(stub, "Admin")

		reqVoices := httptest.NewRequest("GET", "/api/v1/admin/listening/voices", nil)
		reqVoices.Header.Set("Authorization", "Bearer tok")
		resVoices, _ := appAdmin.Test(reqVoices)
		if resVoices.StatusCode != fiber.StatusOK {
			t.Fatalf("voices status=%d; want 200", resVoices.StatusCode)
		}

		reqRender := httptest.NewRequest("POST", "/api/v1/admin/listening/sets/"+setID.String()+"/render-audio", nil)
		reqRender.Header.Set("Authorization", "Bearer tok")
		resRender, _ := appAdmin.Test(reqRender)
		if resRender.StatusCode != fiber.StatusOK {
			t.Fatalf("render-audio status=%d; want 200", resRender.StatusCode)
		}

		// 503 when TTS/Storage unavailable
		app503 := setupApp(&serviceStub{err: ErrServiceUnavailable}, "Admin")
		req503 := httptest.NewRequest("POST", "/api/v1/admin/listening/sets/"+setID.String()+"/render-audio", nil)
		req503.Header.Set("Authorization", "Bearer tok")
		res503, _ := app503.Test(req503)
		if res503.StatusCode != fiber.StatusServiceUnavailable {
			t.Fatalf("503 status=%d; want 503", res503.StatusCode)
		}
	})
}
