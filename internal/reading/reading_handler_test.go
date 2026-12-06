package reading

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
	studentList []ReadingSummary
	studentMeta utils.PaginationMeta
	studentDet  ReadingDetail
	previewData PreviewData
	adminList   []AdminReadingSummary
	adminMeta   utils.PaginationMeta
	adminDet    AdminReadingDetail
	err         error
}

func (s *serviceStub) ListStudent(context.Context, uuid.UUID, Filter) ([]ReadingSummary, utils.PaginationMeta, error) {
	return s.studentList, s.studentMeta, s.err
}
func (s *serviceStub) GetStudentDetail(context.Context, uuid.UUID, uuid.UUID) (ReadingDetail, error) {
	return s.studentDet, s.err
}
func (s *serviceStub) Preview(context.Context, PreviewInput) (PreviewData, error) {
	return s.previewData, s.err
}
func (s *serviceStub) ListAdmin(context.Context, Filter) ([]AdminReadingSummary, utils.PaginationMeta, error) {
	return s.adminList, s.adminMeta, s.err
}
func (s *serviceStub) GetAdminDetail(context.Context, uuid.UUID) (AdminReadingDetail, error) {
	return s.adminDet, s.err
}
func (s *serviceStub) Create(context.Context, ReadingInput) (AdminReadingDetail, error) {
	return s.adminDet, s.err
}
func (s *serviceStub) Update(context.Context, uuid.UUID, ReadingInput) (AdminReadingDetail, error) {
	return s.adminDet, s.err
}
func (s *serviceStub) Delete(context.Context, uuid.UUID) error { return s.err }

func TestReadingHandlerRoutes(t *testing.T) {
	userID := uuid.New()
	readingID := uuid.New()

	setupApp := func(svc Service, role string) *fiber.App {
		app := fiber.New()
		NewHandler(svc, testAuth{userID: userID, role: role}).RegisterRoutes(app)
		return app
	}

	t.Run("student routes require auth and return detail with questions including correct_index", func(t *testing.T) {
		stub := &serviceStub{
			studentList: []ReadingSummary{{ID: readingID, Title: "Pagi Hari", Level: "N5", CharCount: 40, QuestionCount: 1, CompletedEver: true}},
			studentMeta: utils.PaginationMeta{Page: 1, Limit: 10, Total: 1, TotalPages: 1},
			studentDet: ReadingDetail{
				ID:           readingID,
				Title:        "Pagi Hari",
				Level:        "N5",
				Annotation:   Annotation{Paragraphs: []Paragraph{}},
				Translations: []string{"Pagi."},
				Questions: []ReadingQuestion{
					{ID: uuid.New(), PromptText: "Kapan?", Options: []QuestionOption{{Label: "Pagi"}, {Label: "Malam"}}, CorrectIndex: 0, Explanation: "Pagi hari.", OrderIndex: 1},
				},
			},
		}
		app := setupApp(stub, "User")

		resUnauth, _ := app.Test(httptest.NewRequest("GET", "/api/v1/readings", nil))
		if resUnauth.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("unauth status=%d; want 401", resUnauth.StatusCode)
		}

		reqList := httptest.NewRequest("GET", "/api/v1/readings?level=N5", nil)
		reqList.Header.Set("Authorization", "Bearer tok")
		resList, _ := app.Test(reqList)
		if resList.StatusCode != fiber.StatusOK {
			t.Fatalf("list status=%d; want 200", resList.StatusCode)
		}

		reqDet := httptest.NewRequest("GET", "/api/v1/readings/"+readingID.String(), nil)
		reqDet.Header.Set("Authorization", "Bearer tok")
		resDet, _ := app.Test(reqDet)
		if resDet.StatusCode != fiber.StatusOK {
			t.Fatalf("detail status=%d; want 200", resDet.StatusCode)
		}
		var out ReadingDetailResponse
		if err := json.NewDecoder(resDet.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success || len(out.Data.Questions) != 1 || out.Data.Questions[0].CorrectIndex != 0 || out.Data.Questions[0].Explanation != "Pagi hari." {
			t.Fatalf("unexpected student reading detail: %+v", out)
		}
	})

	t.Run("admin routes enforce role, preview matches before :id, and CRUD works", func(t *testing.T) {
		appUser := setupApp(&serviceStub{}, "User")
		reqDenied := httptest.NewRequest("GET", "/api/v1/admin/readings", nil)
		reqDenied.Header.Set("Authorization", "Bearer tok")
		resDenied, _ := appUser.Test(reqDenied)
		if resDenied.StatusCode != fiber.StatusForbidden {
			t.Fatalf("non-admin status=%d; want 403", resDenied.StatusCode)
		}

		stub := &serviceStub{
			previewData: PreviewData{Annotation: Annotation{Paragraphs: []Paragraph{}}, TokenOverrides: []TokenOverride{}, CharCount: 8, ParagraphCount: 1},
			adminDet:    AdminReadingDetail{AdminReadingSummary: AdminReadingSummary{ID: readingID, Title: "Pagi Hari", Level: "N5", Version: 1}},
		}
		appAdmin := setupApp(stub, "Admin")

		// Static POST /admin/readings/preview
		prevBody, _ := json.Marshal(PreviewInput{BodyRaw: "日本語を勉強します。"})
		reqPrev := httptest.NewRequest("POST", "/api/v1/admin/readings/preview", bytes.NewReader(prevBody))
		reqPrev.Header.Set("Authorization", "Bearer tok")
		reqPrev.Header.Set("Content-Type", "application/json")
		resPrev, _ := appAdmin.Test(reqPrev)
		if resPrev.StatusCode != fiber.StatusOK {
			t.Fatalf("preview status=%d; want 200", resPrev.StatusCode)
		}

		// Create -> 201
		createBody, _ := json.Marshal(ReadingInput{Title: "Pagi Hari", Level: "N5", OrderIndex: 1, BodyRaw: "日本語を勉強します。"})
		reqCreate := httptest.NewRequest("POST", "/api/v1/admin/readings", bytes.NewReader(createBody))
		reqCreate.Header.Set("Authorization", "Bearer tok")
		reqCreate.Header.Set("Content-Type", "application/json")
		resCreate, _ := appAdmin.Test(reqCreate)
		if resCreate.StatusCode != fiber.StatusCreated {
			t.Fatalf("create status=%d; want 201", resCreate.StatusCode)
		}

		// Conflict -> 409
		appConflict := setupApp(&serviceStub{err: ErrConflict}, "Admin")
		putBody, _ := json.Marshal(ReadingInput{Title: "Pagi Hari", Level: "N5", OrderIndex: 1, BodyRaw: "日本語を勉強します。", Version: 1})
		reqConflict := httptest.NewRequest("PUT", "/api/v1/admin/readings/"+readingID.String(), bytes.NewReader(putBody))
		reqConflict.Header.Set("Authorization", "Bearer tok")
		reqConflict.Header.Set("Content-Type", "application/json")
		resConflict, _ := appConflict.Test(reqConflict)
		if resConflict.StatusCode != fiber.StatusConflict {
			t.Fatalf("conflict status=%d; want 409", resConflict.StatusCode)
		}

		// Delete -> 200
		reqDel := httptest.NewRequest("DELETE", "/api/v1/admin/readings/"+readingID.String(), nil)
		reqDel.Header.Set("Authorization", "Bearer tok")
		resDel, _ := appAdmin.Test(reqDel)
		if resDel.StatusCode != fiber.StatusOK {
			t.Fatalf("delete status=%d; want 200", resDel.StatusCode)
		}
	})
}
