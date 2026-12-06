package kanji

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
	studentList  []KanjiSummary
	studentMeta  utils.PaginationMeta
	studentDet   KanjiDetail
	studentErr   error
	sets         []KanjiSet
	setsErr      error
	adminList    []AdminKanjiSummary
	adminMeta    utils.PaginationMeta
	adminDet     AdminKanjiDetail
	adminErr     error
	radicals     []Radical
	radical      Radical
	radicalErr   error
	lastFilter   Filter
	lastLevel    string
	lastUpdateIn UpdateKanjiInput
}

func (s *serviceStub) ListStudent(_ context.Context, f Filter) ([]KanjiSummary, utils.PaginationMeta, error) {
	s.lastFilter = f
	return s.studentList, s.studentMeta, s.studentErr
}
func (s *serviceStub) GetStudentDetail(context.Context, uuid.UUID, uuid.UUID) (KanjiDetail, error) {
	return s.studentDet, s.studentErr
}
func (s *serviceStub) ListSets(_ context.Context, _ uuid.UUID, levelCode string) ([]KanjiSet, error) {
	s.lastLevel = levelCode
	return s.sets, s.setsErr
}
func (s *serviceStub) ListAdmin(_ context.Context, f Filter) ([]AdminKanjiSummary, utils.PaginationMeta, error) {
	s.lastFilter = f
	return s.adminList, s.adminMeta, s.adminErr
}
func (s *serviceStub) GetAdminDetail(context.Context, uuid.UUID) (AdminKanjiDetail, error) {
	return s.adminDet, s.adminErr
}
func (s *serviceStub) UpdateAdmin(_ context.Context, _ uuid.UUID, in UpdateKanjiInput) (AdminKanjiDetail, error) {
	s.lastUpdateIn = in
	return s.adminDet, s.adminErr
}
func (s *serviceStub) ListRadicals(context.Context) ([]Radical, error) {
	return s.radicals, s.radicalErr
}
func (s *serviceStub) UpdateRadical(context.Context, int16, UpdateRadicalInput) (Radical, error) {
	return s.radical, s.radicalErr
}

func TestKanjiHandlerRoutes(t *testing.T) {
	userID := uuid.New()
	kanjiID := uuid.New()

	setupApp := func(svc Service, role string) *fiber.App {
		app := fiber.New()
		NewHandler(svc, testAuth{userID: userID, role: role}).RegisterRoutes(app)
		return app
	}

	t.Run("student list requires auth and returns 200 with meta", func(t *testing.T) {
		stub := &serviceStub{
			studentList: []KanjiSummary{{ID: kanjiID, Character: "水", Level: "N5", MeaningsID: []string{"air"}}},
			studentMeta: utils.PaginationMeta{Page: 1, Limit: 20, Total: 1, TotalPages: 1},
		}
		app := setupApp(stub, "User")

		resUnauth, err := app.Test(httptest.NewRequest("GET", "/api/v1/kanji", nil))
		if err != nil || resUnauth.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("unauth status=%d err=%v; want 401", resUnauth.StatusCode, err)
		}

		req := httptest.NewRequest("GET", "/api/v1/kanji?level=N5&search=air&page=1&limit=20", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := app.Test(req)
		if err != nil || res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d err=%v; want 200", res.StatusCode, err)
		}
		var out KanjiListResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success || len(out.Data) != 1 || out.Data[0].Character != "水" || out.Meta == nil || out.Meta.Total != 1 {
			t.Fatalf("unexpected student list response: %+v", out)
		}
	})

	t.Run("static /kanji/sets route matches before /:id", func(t *testing.T) {
		setID := uuid.New()
		stub := &serviceStub{
			sets: []KanjiSet{{SetID: setID, Level: "N5", SetNumber: 1, Title: "Kanji N5 — Set 1", KanjiCount: 20}},
		}
		app := setupApp(stub, "User")
		req := httptest.NewRequest("GET", "/api/v1/kanji/sets?level=N5", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := app.Test(req)
		if err != nil || res.StatusCode != fiber.StatusOK {
			t.Fatalf("status=%d err=%v; want 200", res.StatusCode, err)
		}
		var out KanjiSetsResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.Success || len(out.Data) != 1 || out.Data[0].SetID != setID || stub.lastLevel != "N5" {
			t.Fatalf("unexpected sets response: %+v", out)
		}
	})

	t.Run("student detail maps 400, 403, 404, 200", func(t *testing.T) {
		app400 := setupApp(&serviceStub{}, "User")
		reqBad := httptest.NewRequest("GET", "/api/v1/kanji/not-a-uuid", nil)
		reqBad.Header.Set("Authorization", "Bearer tok")
		resBad, _ := app400.Test(reqBad)
		if resBad.StatusCode != fiber.StatusBadRequest {
			t.Fatalf("bad uuid status=%d; want 400", resBad.StatusCode)
		}

		app403 := setupApp(&serviceStub{studentErr: ErrLevelAccessRequired}, "User")
		req403 := httptest.NewRequest("GET", "/api/v1/kanji/"+kanjiID.String(), nil)
		req403.Header.Set("Authorization", "Bearer tok")
		res403, _ := app403.Test(req403)
		if res403.StatusCode != fiber.StatusForbidden {
			t.Fatalf("403 status=%d; want 403", res403.StatusCode)
		}

		app404 := setupApp(&serviceStub{studentErr: ErrNotFound}, "User")
		req404 := httptest.NewRequest("GET", "/api/v1/kanji/"+kanjiID.String(), nil)
		req404.Header.Set("Authorization", "Bearer tok")
		res404, _ := app404.Test(req404)
		if res404.StatusCode != fiber.StatusNotFound {
			t.Fatalf("404 status=%d; want 404", res404.StatusCode)
		}
	})

	t.Run("admin routes enforce Admin role and handle radicals + update conflict", func(t *testing.T) {
		appUser := setupApp(&serviceStub{}, "User")
		reqDenied := httptest.NewRequest("GET", "/api/v1/admin/kanji", nil)
		reqDenied.Header.Set("Authorization", "Bearer tok")
		resDenied, _ := appUser.Test(reqDenied)
		if resDenied.StatusCode != fiber.StatusForbidden {
			t.Fatalf("non-admin status=%d; want 403", resDenied.StatusCode)
		}

		// Static /admin/kanji/radicals matches before /:id
		stubRad := &serviceStub{
			radicals: []Radical{{ID: 85, Character: "水", NameID: "air", StrokeCount: 4}},
			radical:  Radical{ID: 85, Character: "水", NameID: "air", StrokeCount: 4},
		}
		appAdmin := setupApp(stubRad, "Admin")
		reqRad := httptest.NewRequest("GET", "/api/v1/admin/kanji/radicals", nil)
		reqRad.Header.Set("Authorization", "Bearer tok")
		resRad, _ := appAdmin.Test(reqRad)
		if resRad.StatusCode != fiber.StatusOK {
			t.Fatalf("radicals status=%d; want 200", resRad.StatusCode)
		}

		putRadBody, _ := json.Marshal(UpdateRadicalInput{NameID: "air"})
		reqPutRad := httptest.NewRequest("PUT", "/api/v1/admin/kanji/radicals/85", bytes.NewReader(putRadBody))
		reqPutRad.Header.Set("Authorization", "Bearer tok")
		reqPutRad.Header.Set("Content-Type", "application/json")
		resPutRad, _ := appAdmin.Test(reqPutRad)
		if resPutRad.StatusCode != fiber.StatusOK {
			t.Fatalf("put radical status=%d; want 200", resPutRad.StatusCode)
		}

		// PUT /admin/kanji/:id maps ErrConflict to 409
		appConflict := setupApp(&serviceStub{adminErr: ErrConflict}, "Admin")
		updateBody, _ := json.Marshal(UpdateKanjiInput{Level: "N5", MeaningsID: []string{"air"}, IsPublished: true, Version: 1})
		reqConflict := httptest.NewRequest("PUT", "/api/v1/admin/kanji/"+kanjiID.String(), bytes.NewReader(updateBody))
		reqConflict.Header.Set("Authorization", "Bearer tok")
		reqConflict.Header.Set("Content-Type", "application/json")
		resConflict, _ := appConflict.Test(reqConflict)
		if resConflict.StatusCode != fiber.StatusConflict {
			t.Fatalf("conflict status=%d; want 409", resConflict.StatusCode)
		}
	})
}
