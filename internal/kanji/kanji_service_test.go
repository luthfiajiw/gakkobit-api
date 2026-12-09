package kanji

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"nihon-no-hikari-api/pkg/kanastroke"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type stubLevelAccess struct {
	allow bool
	err   error
}

func (s stubLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return s.allow, s.err
}

type mockKanjiRepo struct {
	tz             string
	studentItems   []KanjiSummary
	adminItems     []AdminKanjiSummary
	details        map[uuid.UUID]AdminKanjiDetail
	kotobaExamples map[string][]KotobaExample
	manualExamples map[uuid.UUID][]ManualExample
	levelByCode    map[string]uuid.UUID
	radicals       map[int16]Radical
	publishedRows  []PublishedSetKanjiRow
	setStats       map[uuid.UUID]SetSRSStats
}

func newMockKanjiRepo() *mockKanjiRepo {
	return &mockKanjiRepo{
		tz:             "Asia/Jakarta",
		details:        make(map[uuid.UUID]AdminKanjiDetail),
		kotobaExamples: make(map[string][]KotobaExample),
		manualExamples: make(map[uuid.UUID][]ManualExample),
		levelByCode: map[string]uuid.UUID{
			"N5": uuid.MustParse("11111111-1111-1111-1111-111111111115"),
			"N4": uuid.MustParse("11111111-1111-1111-1111-111111111114"),
		},
		radicals: map[int16]Radical{
			85: {ID: 85, Character: "水", NameID: "", StrokeCount: 4},
		},
		setStats: make(map[uuid.UUID]SetSRSStats),
	}
}

func (m *mockKanjiRepo) UseTx(pgx.Tx) Repository { return m }

func (m *mockKanjiRepo) GetUserTimezone(context.Context, uuid.UUID) (string, error) {
	return m.tz, nil
}

func (m *mockKanjiRepo) ListStudentPaginated(context.Context, Filter) ([]KanjiSummary, int, error) {
	return m.studentItems, len(m.studentItems), nil
}

func (m *mockKanjiRepo) ListAdminPaginated(context.Context, Filter) ([]AdminKanjiSummary, int, error) {
	return m.adminItems, len(m.adminItems), nil
}

func (m *mockKanjiRepo) GetByID(_ context.Context, id uuid.UUID, admin bool) (AdminKanjiDetail, error) {
	d, ok := m.details[id]
	if !ok || (!admin && !d.IsPublished) {
		return AdminKanjiDetail{}, ErrNotFound
	}
	return d, nil
}

func (m *mockKanjiRepo) ListKotobaExamples(_ context.Context, character string, _ *uuid.UUID, _ int) ([]KotobaExample, error) {
	if ex, ok := m.kotobaExamples[character]; ok {
		return ex, nil
	}
	return make([]KotobaExample, 0), nil
}

func (m *mockKanjiRepo) ListManualExamples(_ context.Context, kanjiID uuid.UUID) ([]ManualExample, error) {
	if ex, ok := m.manualExamples[kanjiID]; ok {
		return ex, nil
	}
	return make([]ManualExample, 0), nil
}

func (m *mockKanjiRepo) LockKanjiVersion(_ context.Context, id uuid.UUID) (int, error) {
	d, ok := m.details[id]
	if !ok {
		return 0, ErrNotFound
	}
	return d.Version, nil
}

func (m *mockKanjiRepo) ResolveLevelID(_ context.Context, code string, levelID *uuid.UUID) (*uuid.UUID, error) {
	if code != "" {
		id, ok := m.levelByCode[code]
		if !ok {
			return nil, FieldErrors{"level": "Level belum tersedia."}
		}
		return &id, nil
	}
	return levelID, nil
}

func (m *mockKanjiRepo) UpdateKanjiAndExamples(_ context.Context, id uuid.UUID, levelID *uuid.UUID, in UpdateKanjiInput) error {
	d, ok := m.details[id]
	if !ok {
		return ErrNotFound
	}
	if d.Version != in.Version {
		return ErrConflict
	}
	d.Level = in.Level
	d.LevelID = levelID
	d.OrderIndex = in.OrderIndex
	d.MeaningsID = in.MeaningsID
	d.Onyomi = in.Onyomi
	d.Kunyomi = in.Kunyomi
	d.Frequency = in.Frequency
	d.IsPublished = in.IsPublished
	d.Version++
	m.details[id] = d

	manual := make([]ManualExample, 0, len(in.ManualExamples))
	for i, ex := range in.ManualExamples {
		manual = append(manual, ManualExample{
			ID:         uuid.New(),
			Word:       ex.Word,
			Reading:    ex.Reading,
			Furigana:   ex.Furigana,
			MeaningID:  ex.MeaningID,
			OrderIndex: i + 1,
		})
	}
	m.manualExamples[id] = manual
	return nil
}

func (m *mockKanjiRepo) ListRadicals(context.Context) ([]Radical, error) {
	out := make([]Radical, 0, len(m.radicals))
	for _, r := range m.radicals {
		out = append(out, r)
	}
	return out, nil
}

func (m *mockKanjiRepo) UpdateRadicalName(_ context.Context, id int16, nameID string) (Radical, error) {
	r, ok := m.radicals[id]
	if !ok {
		return Radical{}, ErrRadicalNotFound
	}
	r.NameID = nameID
	m.radicals[id] = r
	return r, nil
}

func (m *mockKanjiRepo) ListPublishedForSets(_ context.Context, levelCode string) ([]PublishedSetKanjiRow, error) {
	if levelCode == "" {
		return m.publishedRows, nil
	}
	filtered := make([]PublishedSetKanjiRow, 0)
	for _, r := range m.publishedRows {
		if r.LevelCode == levelCode {
			filtered = append(filtered, r)
		}
	}
	return filtered, nil
}

func (m *mockKanjiRepo) GetSetSRSStats(_ context.Context, _ uuid.UUID, _ []uuid.UUID, _ time.Time) (map[uuid.UUID]SetSRSStats, error) {
	return m.setStats, nil
}

func TestKanjiServiceAutomatic20KanjiSetsAndDeterministicIDs(t *testing.T) {
	repo := newMockKanjiRepo()
	n5ID := repo.levelByCode["N5"]
	userID := uuid.New()

	for i := 0; i < 25; i++ {
		repo.publishedRows = append(repo.publishedRows, PublishedSetKanjiRow{
			ID:         uuid.New(),
			LevelID:    n5ID,
			LevelCode:  "N5",
			Character:  fmt.Sprintf("字%d", i+1),
			MeaningsID: []string{"arti"},
		})
	}

	set1ID := DeterministicSetID(n5ID, 1)
	set2ID := DeterministicSetID(n5ID, 2)
	if set1ID == set2ID || set1ID != DeterministicSetID(n5ID, 1) {
		t.Fatalf("DeterministicSetID not stable/distinct: set1=%s set2=%s", set1ID, set2ID)
	}

	enrolledAt := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
	repo.setStats[set1ID] = SetSRSStats{
		SetID:         set1ID,
		Enrolled:      true,
		EnrolledAt:    &enrolledAt,
		TotalCards:    20,
		NewCards:      15,
		LearningCards: 3,
		MasteredCards: 2,
		DueCards:      1,
	}

	svc := NewService(nil, repo, nil)
	sets, err := svc.ListSets(context.Background(), userID, "n5")
	if err != nil {
		t.Fatalf("ListSets() error = %v", err)
	}
	if len(sets) != 2 {
		t.Fatalf("expected 2 sets for 25 kanji, got %d", len(sets))
	}
	if sets[0].SetID != set1ID || sets[0].SetNumber != 1 || sets[0].KanjiCount != 20 || !sets[0].Enrolled || sets[0].MasteredCards != 2 {
		t.Fatalf("unexpected set 1: %+v", sets[0])
	}
	if sets[1].SetID != set2ID || sets[1].SetNumber != 2 || sets[1].KanjiCount != 5 || sets[1].Enrolled {
		t.Fatalf("unexpected set 2: %+v", sets[1])
	}

	resolved, err := svc.ResolveSet(context.Background(), set2ID)
	if err != nil {
		t.Fatalf("ResolveSet(set2) error = %v", err)
	}
	if resolved.LevelID != n5ID || resolved.SetNumber != 2 || len(resolved.KanjiIDs) != 5 {
		t.Fatalf("unexpected resolved set 2: %+v", resolved)
	}

	if _, err := svc.ResolveSet(context.Background(), uuid.New()); !errors.Is(err, ErrSetNotFound) {
		t.Fatalf("expected ErrSetNotFound for unknown set, got %v", err)
	}

	// ListSets excludes inactive/denied levels via LevelAccessChecker
	n4ID := repo.levelByCode["N4"]
	repo.publishedRows = append(repo.publishedRows, PublishedSetKanjiRow{
		ID:         uuid.New(),
		LevelID:    n4ID,
		LevelCode:  "N4",
		Character:  "休",
		MeaningsID: []string{"istirahat"},
	})
	onlyN5 := stubLevelAccessFunc(func(_ context.Context, _, levelID uuid.UUID) (bool, error) {
		return levelID == n5ID, nil
	})
	gatedSvc := NewService(nil, repo, onlyN5)
	allActiveSets, err := gatedSvc.ListSets(context.Background(), userID, "")
	if err != nil {
		t.Fatalf("gatedSvc.ListSets(\"\") error = %v", err)
	}
	if len(allActiveSets) != 2 {
		t.Fatalf("expected only 2 N5 sets when N4 is inactive, got %d (%+v)", len(allActiveSets), allActiveSets)
	}
	n4Sets, err := gatedSvc.ListSets(context.Background(), userID, "N4")
	if err != nil {
		t.Fatalf("gatedSvc.ListSets(\"N4\") error = %v", err)
	}
	if len(n4Sets) != 0 {
		t.Fatalf("expected 0 sets for inactive N4, got %d", len(n4Sets))
	}
}

type stubLevelAccessFunc func(ctx context.Context, userID, levelID uuid.UUID) (bool, error)

func (f stubLevelAccessFunc) CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error) {
	return f(ctx, userID, levelID)
}

func TestKanjiServiceStudentDetailAndLevelAccess(t *testing.T) {
	repo := newMockKanjiRepo()
	n5ID := repo.levelByCode["N5"]
	kanjiID := uuid.New()
	draftID := uuid.New()
	userID := uuid.New()

	repo.details[kanjiID] = AdminKanjiDetail{
		AdminKanjiSummary: AdminKanjiSummary{
			ID:            kanjiID,
			Character:     "水",
			Level:         "N5",
			LevelID:       &n5ID,
			MeaningsID:    []string{"air"},
			MeaningsEN:    []string{"water"},
			Onyomi:        []string{"スイ"},
			Kunyomi:       []string{"みず"},
			StrokeCount:   4,
			IsPublished:   true,
			Version:       2,
			HasStrokeData: true,
		},
		StrokeData: &kanastroke.Data{ViewBox: 109, Strokes: []kanastroke.Stroke{{Path: "M10,10 c1,1 2,2 3,3"}}},
	}
	repo.details[draftID] = AdminKanjiDetail{
		AdminKanjiSummary: AdminKanjiSummary{
			ID:          draftID,
			Character:   "火",
			IsPublished: false,
			Version:     1,
		},
	}
	repo.kotobaExamples["水"] = []KotobaExample{{VocabularyID: uuid.New(), Kanji: "水", Translation: "air", Level: "N5"}}
	repo.manualExamples[kanjiID] = []ManualExample{{ID: uuid.New(), Word: "水曜日", Reading: "すいようび", MeaningID: "hari Rabu", OrderIndex: 1}}

	// Draft returns ErrNotFound for student
	svc := NewService(nil, repo, nil)
	if _, err := svc.GetStudentDetail(context.Background(), userID, draftID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for draft, got %v", err)
	}

	// Denied level access returns ErrLevelAccessRequired
	deniedSvc := NewService(nil, repo, stubLevelAccess{allow: false})
	if _, err := deniedSvc.GetStudentDetail(context.Background(), userID, kanjiID); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("expected ErrLevelAccessRequired, got %v", err)
	}

	// Published returns both kotoba_examples and manual_examples
	detail, err := svc.GetStudentDetail(context.Background(), userID, kanjiID)
	if err != nil {
		t.Fatalf("GetStudentDetail() error = %v", err)
	}
	if detail.Character != "水" || len(detail.KotobaExamples) != 1 || len(detail.ManualExamples) != 1 || detail.StrokeData == nil {
		t.Fatalf("unexpected student detail: %+v", detail)
	}
}

func TestKanjiServiceAdminUpdateValidationAndOptimisticLock(t *testing.T) {
	repo := newMockKanjiRepo()
	kanjiID := uuid.New()
	repo.details[kanjiID] = AdminKanjiDetail{
		AdminKanjiSummary: AdminKanjiSummary{
			ID:          kanjiID,
			Character:   "水",
			StrokeCount: 4,
			IsPublished: false,
			Version:     3,
		},
	}

	svc := NewService(nil, repo, nil)

	// Publish without meanings_id rejected with FieldErrors
	_, err := svc.UpdateAdmin(context.Background(), kanjiID, UpdateKanjiInput{
		Level:       "N5",
		IsPublished: true,
		Version:     3,
	})
	var fe FieldErrors
	if !errors.As(err, &fe) || fe["meanings_id"] == "" {
		t.Fatalf("expected meanings_id FieldError, got %v", err)
	}

	// Publish without level rejected
	_, err = svc.UpdateAdmin(context.Background(), kanjiID, UpdateKanjiInput{
		MeaningsID:  []string{"air"},
		IsPublished: true,
		Version:     3,
	})
	if !errors.As(err, &fe) || fe["level"] == "" {
		t.Fatalf("expected level FieldError, got %v", err)
	}

	// Stale version returns ErrConflict
	_, err = svc.UpdateAdmin(context.Background(), kanjiID, UpdateKanjiInput{
		Level:       "N5",
		MeaningsID:  []string{"air"},
		IsPublished: true,
		Version:     2,
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on stale version, got %v", err)
	}

	// Valid publish updates version and replaces manual examples with default furigana
	updated, err := svc.UpdateAdmin(context.Background(), kanjiID, UpdateKanjiInput{
		Level:       "N5",
		OrderIndex:  1,
		MeaningsID:  []string{" air ", "air", ""},
		Onyomi:      []string{"スイ"},
		Kunyomi:     []string{"みず"},
		IsPublished: true,
		Version:     3,
		ManualExamples: []ManualExampleInput{
			{Word: "水曜日", Reading: "すいようび", MeaningID: "hari Rabu"},
		},
	})
	if err != nil {
		t.Fatalf("UpdateAdmin() error = %v", err)
	}
	if !updated.IsPublished || updated.Version != 4 || len(updated.MeaningsID) != 1 || updated.MeaningsID[0] != "air" || len(updated.ManualExamples) != 1 || len(updated.ManualExamples[0].Furigana) != 1 {
		t.Fatalf("unexpected updated detail: %+v", updated)
	}

	// UpdateRadical validates bounds and updates name_id
	if _, err := svc.UpdateRadical(context.Background(), 215, UpdateRadicalInput{NameID: "air"}); !errors.As(err, &fe) {
		t.Fatalf("expected FieldErrors for radical id 215, got %v", err)
	}
	rad, err := svc.UpdateRadical(context.Background(), 85, UpdateRadicalInput{NameID: " air "})
	if err != nil || rad.NameID != "air" {
		t.Fatalf("UpdateRadical() failed: rad=%+v err=%v", rad, err)
	}
}
