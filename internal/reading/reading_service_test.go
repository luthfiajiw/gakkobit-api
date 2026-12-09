package reading

import (
	"context"
	"errors"
	"testing"
	"time"

	"nihon-no-hikari-api/pkg/jatokenizer"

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

type mockReadingRepo struct {
	tz          string
	levelByCode map[string]uuid.UUID
	glosses     map[string]GlossMatch
	readings    map[uuid.UUID]struct {
		detail    AdminReadingDetail
		overrides []TokenOverride
	}
	questions map[uuid.UUID][]ReadingQuestion
	completed map[uuid.UUID]bool
}

func newMockReadingRepo() *mockReadingRepo {
	return &mockReadingRepo{
		tz: "Asia/Jakarta",
		levelByCode: map[string]uuid.UUID{
			"N5": uuid.MustParse("11111111-1111-1111-1111-111111111115"),
			"N4": uuid.MustParse("11111111-1111-1111-1111-111111111114"),
		},
		glosses: make(map[string]GlossMatch),
		readings: make(map[uuid.UUID]struct {
			detail    AdminReadingDetail
			overrides []TokenOverride
		}),
		questions: make(map[uuid.UUID][]ReadingQuestion),
		completed: make(map[uuid.UUID]bool),
	}
}

func (m *mockReadingRepo) UseTx(pgx.Tx) Repository { return m }
func (m *mockReadingRepo) GetUserTimezone(context.Context, uuid.UUID) (string, error) {
	return m.tz, nil
}
func (m *mockReadingRepo) ResolveLevelID(_ context.Context, code string, levelID *uuid.UUID) (uuid.UUID, error) {
	if code != "" {
		if id, ok := m.levelByCode[code]; ok {
			return id, nil
		}
		return uuid.Nil, FieldErrors{"level": "Level belum tersedia."}
	}
	if levelID != nil {
		return *levelID, nil
	}
	return uuid.Nil, FieldErrors{"level": "Level wajib dipilih."}
}
func (m *mockReadingRepo) LookupGlosses(_ context.Context, terms []string) (map[string]GlossMatch, error) {
	out := make(map[string]GlossMatch)
	for _, t := range terms {
		if g, ok := m.glosses[t]; ok {
			out[t] = g
		}
	}
	return out, nil
}
func (m *mockReadingRepo) ListStudentPaginated(_ context.Context, _ uuid.UUID, _ time.Time, _ Filter) ([]ReadingSummary, int, error) {
	out := make([]ReadingSummary, 0)
	for _, rec := range m.readings {
		if !rec.detail.IsPublished {
			continue
		}
		out = append(out, ReadingSummary{
			ID:             rec.detail.ID,
			Title:          rec.detail.Title,
			Level:          rec.detail.Level,
			OrderIndex:     rec.detail.OrderIndex,
			CharCount:      rec.detail.CharCount,
			ParagraphCount: rec.detail.ParagraphCount,
			QuestionCount:  len(m.questions[rec.detail.ID]),
			CompletedEver:  m.completed[rec.detail.ID],
			CompletedToday: m.completed[rec.detail.ID],
			levelID:        rec.detail.LevelID,
		})
	}
	return out, len(out), nil
}
func (m *mockReadingRepo) GetStudentDetail(_ context.Context, _ uuid.UUID, _ time.Time, id uuid.UUID) (ReadingDetail, uuid.UUID, error) {
	rec, ok := m.readings[id]
	if !ok || !rec.detail.IsPublished {
		return ReadingDetail{}, uuid.Nil, ErrNotFound
	}
	return ReadingDetail{
		ID:             rec.detail.ID,
		Title:          rec.detail.Title,
		Level:          rec.detail.Level,
		OrderIndex:     rec.detail.OrderIndex,
		BodyRaw:        rec.detail.BodyRaw,
		CharCount:      rec.detail.CharCount,
		Annotation:     rec.detail.Annotation,
		Translations:   rec.detail.Translations,
		CompletedEver:  m.completed[id],
		CompletedToday: m.completed[id],
	}, rec.detail.LevelID, nil
}
func (m *mockReadingRepo) ListQuestionsByReadingID(_ context.Context, readingID uuid.UUID) ([]ReadingQuestion, error) {
	if qs, ok := m.questions[readingID]; ok {
		return qs, nil
	}
	return make([]ReadingQuestion, 0), nil
}
func (m *mockReadingRepo) ListAdminPaginated(context.Context, Filter) ([]AdminReadingSummary, int, error) {
	out := make([]AdminReadingSummary, 0, len(m.readings))
	for _, rec := range m.readings {
		out = append(out, rec.detail.AdminReadingSummary)
	}
	return out, len(out), nil
}
func (m *mockReadingRepo) GetAdminDetail(_ context.Context, id uuid.UUID) (AdminReadingDetail, error) {
	rec, ok := m.readings[id]
	if !ok {
		return AdminReadingDetail{}, ErrNotFound
	}
	d := rec.detail
	d.TokenOverrides = rec.overrides
	return d, nil
}
func (m *mockReadingRepo) LockReadingForUpdate(_ context.Context, id uuid.UUID) (int, string, []TokenOverride, error) {
	rec, ok := m.readings[id]
	if !ok {
		return 0, "", nil, ErrNotFound
	}
	return rec.detail.Version, rec.detail.BodyRaw, rec.overrides, nil
}
func (m *mockReadingRepo) CreateReadingAndQuestions(_ context.Context, id, levelID uuid.UUID, in ReadingInput, stored StoredAnnotation) error {
	m.readings[id] = struct {
		detail    AdminReadingDetail
		overrides []TokenOverride
	}{
		detail: AdminReadingDetail{
			AdminReadingSummary: AdminReadingSummary{
				ID:             id,
				Title:          in.Title,
				Level:          in.Level,
				LevelID:        levelID,
				OrderIndex:     in.OrderIndex,
				CharCount:      CountNonSpaceRunes(in.BodyRaw),
				ParagraphCount: len(stored.Paragraphs),
				QuestionCount:  len(in.Questions),
				IsPublished:    in.IsPublished,
				Version:        1,
			},
			BodyRaw:      in.BodyRaw,
			Annotation:   Annotation{Paragraphs: stored.Paragraphs},
			Translations: in.Translations,
		},
		overrides: stored.Overrides,
	}
	qs := make([]ReadingQuestion, 0, len(in.Questions))
	for i, q := range in.Questions {
		qs = append(qs, ReadingQuestion{ID: uuid.New(), PromptText: q.PromptText, Options: q.Options, CorrectIndex: q.CorrectIndex, Explanation: q.Explanation, OrderIndex: i + 1})
	}
	m.questions[id] = qs
	return nil
}
func (m *mockReadingRepo) UpdateReadingAndQuestions(_ context.Context, id, levelID uuid.UUID, in ReadingInput, stored StoredAnnotation) error {
	rec, ok := m.readings[id]
	if !ok {
		return ErrNotFound
	}
	if rec.detail.Version != in.Version {
		return ErrConflict
	}
	rec.detail.Title = in.Title
	rec.detail.Level = in.Level
	rec.detail.LevelID = levelID
	rec.detail.OrderIndex = in.OrderIndex
	rec.detail.BodyRaw = in.BodyRaw
	rec.detail.CharCount = CountNonSpaceRunes(in.BodyRaw)
	rec.detail.ParagraphCount = len(stored.Paragraphs)
	rec.detail.Annotation = Annotation{Paragraphs: stored.Paragraphs}
	rec.detail.Translations = in.Translations
	rec.detail.IsPublished = in.IsPublished
	rec.detail.Version++
	rec.overrides = stored.Overrides
	m.readings[id] = rec

	qs := make([]ReadingQuestion, 0, len(in.Questions))
	for i, q := range in.Questions {
		qs = append(qs, ReadingQuestion{ID: uuid.New(), PromptText: q.PromptText, Options: q.Options, CorrectIndex: q.CorrectIndex, Explanation: q.Explanation, OrderIndex: i + 1})
	}
	m.questions[id] = qs
	return nil
}
func (m *mockReadingRepo) DeleteReading(_ context.Context, id uuid.UUID) error {
	if _, ok := m.readings[id]; !ok {
		return ErrNotFound
	}
	delete(m.readings, id)
	return nil
}

func TestSplitParagraphsAndSentences(t *testing.T) {
	body := "私は学生です。毎日日本語を勉強します！\r\n\r\n「今日はいい天気ですね。」と思いました？"
	paras := SplitParagraphs(body)
	if len(paras) != 2 {
		t.Fatalf("expected 2 paragraphs, got %d: %+v", len(paras), paras)
	}
	s0 := SplitSentences(paras[0])
	if len(s0) != 2 || s0[0] != "私は学生です。" || s0[1] != "毎日日本語を勉強します！" {
		t.Fatalf("unexpected paragraph 0 sentences: %+v", s0)
	}
	s1 := SplitSentences(paras[1])
	if len(s1) != 2 || s1[0] != "「今日はいい天気ですね。」" || s1[1] != "と思いました？" {
		t.Fatalf("unexpected paragraph 1 sentences: %+v", s1)
	}
}

func TestReadingServiceAnnotateOverridesSurvivalAndAccess(t *testing.T) {
	tok, err := jatokenizer.NewIPATokenizer()
	if err != nil {
		t.Fatal(err)
	}
	repo := newMockReadingRepo()
	vocabID := uuid.New()
	repo.glosses["勉強"] = GlossMatch{GlossID: "belajar", VocabularyID: &vocabID}
	repo.glosses["飲む"] = GlossMatch{GlossID: "minum"}

	svc := NewService(nil, repo, tok, nil)

	body := "毎日勉強します。\n\nコーヒーを飲みました。"
	customGloss := "belajar giat"
	customReading := "まいにち"

	// 1. Preview returns annotation with auto-gloss and override without saving
	preview, err := svc.Preview(context.Background(), PreviewInput{
		BodyRaw: body,
		TokenOverrides: []TokenOverride{
			{Paragraph: 0, Sentence: 0, Token: 0, Reading: &customReading, GlossID: &customGloss},
		},
	})
	if err != nil {
		t.Fatalf("Preview() error = %v", err)
	}
	if preview.ParagraphCount != 2 || len(preview.Annotation.Paragraphs) != 2 {
		t.Fatalf("unexpected preview paragraph count: %+v", preview)
	}
	firstTok := preview.Annotation.Paragraphs[0].Sentences[0].Tokens[0]
	if firstTok.Reading != customReading || firstTok.GlossID != customGloss {
		t.Fatalf("override not applied on preview token: %+v", firstTok)
	}
	// Second token in paragraph 0 sentence 0 should match Kotoba gloss for 勉強
	secondTok := preview.Annotation.Paragraphs[0].Sentences[0].Tokens[1]
	if secondTok.GlossID != "belajar" || secondTok.VocabularyID == nil || *secondTok.VocabularyID != vocabID {
		t.Fatalf("expected Kotoba gloss for 勉強, got %+v", secondTok)
	}

	// 2. Create with override, then update title with same body_raw & nil TokenOverrides -> overrides MUST survive!
	created, err := svc.Create(context.Background(), ReadingInput{
		Title:        "Kegiatan Harian",
		Level:        "N5",
		OrderIndex:   1,
		BodyRaw:      body,
		Translations: []string{"Saya belajar setiap hari.", "Saya minum kopi."},
		TokenOverrides: []TokenOverride{
			{Paragraph: 0, Sentence: 0, Token: 0, Reading: &customReading, GlossID: &customGloss},
		},
		Questions: []QuestionInput{
			{
				PromptText:   "Apa yang diminum?",
				Options:      []QuestionOption{{Label: "Kopi"}, {Label: "Teh"}},
				CorrectIndex: 0,
				Explanation:  "Teks menyebut コーヒー (kopi).",
			},
		},
		IsPublished: true,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if len(created.TokenOverrides) != 1 || created.Annotation.Paragraphs[0].Sentences[0].Tokens[0].GlossID != customGloss {
		t.Fatalf("override not saved on create: %+v", created)
	}

	// Update title only (TokenOverrides omitted / nil, body_raw unchanged)
	updated, err := svc.Update(context.Background(), created.ID, ReadingInput{
		Title:        "Kegiatan Harian (Revisi)",
		Level:        "N5",
		OrderIndex:   1,
		BodyRaw:      body,
		Translations: created.Translations,
		Questions:    []QuestionInput{{PromptText: "Apa yang diminum?", Options: []QuestionOption{{Label: "Kopi"}, {Label: "Teh"}}, CorrectIndex: 0}},
		IsPublished:  true,
		Version:      1,
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if updated.Version != 2 || len(updated.TokenOverrides) != 1 || updated.Annotation.Paragraphs[0].Sentences[0].Tokens[0].GlossID != customGloss {
		t.Fatalf("overrides did not survive update when body_raw unchanged: %+v", updated)
	}

	// Stale version returns ErrConflict
	if _, err := svc.Update(context.Background(), created.ID, ReadingInput{
		Title:      "Stale",
		Level:      "N5",
		OrderIndex: 1,
		BodyRaw:    body,
		Version:    1,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on stale version, got %v", err)
	}

	// LevelAccessChecker gates student detail
	deniedSvc := NewService(nil, repo, tok, stubLevelAccess{allow: false})
	if _, err := deniedSvc.GetStudentDetail(context.Background(), uuid.New(), created.ID); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("expected ErrLevelAccessRequired, got %v", err)
	}

	// ListStudent excludes inactive/denied levels while keeping active ones
	n4Reading, err := svc.Create(context.Background(), ReadingInput{
		Title:        "Bacaan N4",
		Level:        "N4",
		OrderIndex:   2,
		BodyRaw:      "明日東京へ行きます。",
		Translations: []string{"Besok pergi ke Tokyo."},
		Questions:    []QuestionInput{{PromptText: "Ke mana?", Options: []QuestionOption{{Label: "Tokyo"}, {Label: "Osaka"}}, CorrectIndex: 0}},
		IsPublished:  true,
	})
	if err != nil {
		t.Fatalf("Create(N4) error = %v", err)
	}
	n5ID := repo.levelByCode["N5"]
	onlyN5 := stubLevelAccessFunc(func(_ context.Context, _, levelID uuid.UUID) (bool, error) {
		return levelID == n5ID, nil
	})
	gatedSvc := NewService(nil, repo, tok, onlyN5)
	studentList, meta, err := gatedSvc.ListStudent(context.Background(), uuid.New(), Filter{})
	if err != nil {
		t.Fatalf("ListStudent error = %v", err)
	}
	if len(studentList) != 1 || meta.Total != 1 || studentList[0].ID != created.ID || studentList[0].ID == n4Reading.ID {
		t.Fatalf("expected only N5 reading, got len=%d meta=%+v items=%+v", len(studentList), meta, studentList)
	}
}

type stubLevelAccessFunc func(ctx context.Context, userID, levelID uuid.UUID) (bool, error)

func (f stubLevelAccessFunc) CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error) {
	return f(ctx, userID, levelID)
}
