package jlpt

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/grammar"
	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type fakeActivityRecorder struct {
	recorded []activity.RecordInput
}

func (f *fakeActivityRecorder) Record(_ context.Context, in activity.RecordInput) (activity.RecordResult, error) {
	f.recorded = append(f.recorded, in)
	return activity.RecordResult{
		Recorded:      true,
		XPAwarded:     in.XP,
		TodayXP:       int(in.XP),
		DailyXPGoal:   50,
		CurrentStreak: 1,
	}, nil
}

type memMistakesRepo struct {
	tz       string
	items    map[uuid.UUID]StoredMistakeItem
	byKey    map[string]uuid.UUID
	logs     []MondaiAnswerLogInput
	payloads map[string]ResolvedSourcePayload
	recs     []WeaknessRecommendation
}

func newMemMistakesRepo() *memMistakesRepo {
	return &memMistakesRepo{
		tz:       "Asia/Jakarta",
		items:    make(map[uuid.UUID]StoredMistakeItem),
		byKey:    make(map[string]uuid.UUID),
		logs:     []MondaiAnswerLogInput{},
		payloads: make(map[string]ResolvedSourcePayload),
		recs:     []WeaknessRecommendation{},
	}
}

func (r *memMistakesRepo) UseTx(pgx.Tx) MistakesRepository { return r }
func (r *memMistakesRepo) GetUserTimezone(context.Context, uuid.UUID) (string, error) {
	return r.tz, nil
}
func (r *memMistakesRepo) UpsertMistake(_ context.Context, userID uuid.UUID, sourceType MistakeSourceType, itemKey string, sourceContext MistakeSourceContext, levelCode, section, mondaiType string, wrongAt time.Time) error {
	k := userID.String() + "|" + string(sourceType) + "|" + itemKey
	if id, ok := r.byKey[k]; ok {
		cur := r.items[id]
		cur.Status = MistakeStatusActive
		cur.WrongCount++
		cur.ConsecutiveCorrectDays = 0
		cur.LastWrongAt = wrongAt
		cur.MasteredAt = nil
		cur.ArchivedAt = nil
		r.items[id] = cur
		return nil
	}
	id := uuid.New()
	r.byKey[k] = id
	r.items[id] = StoredMistakeItem{
		ID:            id,
		UserID:        userID,
		SourceType:    sourceType,
		ItemKey:       itemKey,
		SourceContext: sourceContext,
		LevelCode:     NormalizeLevelCode(levelCode),
		Section:       section,
		MondaiType:    mondaiType,
		Status:        MistakeStatusActive,
		WrongCount:    1,
		LastWrongAt:   wrongAt,
	}
	return nil
}
func (r *memMistakesRepo) InsertMondaiAnswerLog(_ context.Context, in MondaiAnswerLogInput) error {
	r.logs = append(r.logs, in)
	return nil
}
func (r *memMistakesRepo) GetMistakeCounts(_ context.Context, userID uuid.UUID) (MistakeCounts, error) {
	var c MistakeCounts
	for _, m := range r.items {
		if m.UserID != userID {
			continue
		}
		switch m.Status {
		case MistakeStatusActive:
			c.Active++
		case MistakeStatusMastered:
			c.Mastered++
		case MistakeStatusArchived:
			c.Archived++
		}
	}
	return c, nil
}
func (r *memMistakesRepo) ListMistakes(_ context.Context, userID uuid.UUID, f MistakeFilter) ([]StoredMistakeItem, utils.PaginationMeta, error) {
	out := make([]StoredMistakeItem, 0)
	for _, m := range r.items {
		if m.UserID != userID {
			continue
		}
		if f.Status != "" && string(m.Status) != f.Status {
			continue
		}
		out = append(out, m)
	}
	return out, utils.BuildPaginationMeta(f.Pagination, len(out)), nil
}
func (r *memMistakesRepo) GetMistake(_ context.Context, userID, mistakeID uuid.UUID) (StoredMistakeItem, error) {
	m, ok := r.items[mistakeID]
	if !ok || m.UserID != userID {
		return StoredMistakeItem{}, ErrNotFound
	}
	return m, nil
}
func (r *memMistakesRepo) UpdateMistakeStatus(_ context.Context, userID, mistakeID uuid.UUID, status MistakeStatus, archivedAt *time.Time) (StoredMistakeItem, error) {
	m, ok := r.items[mistakeID]
	if !ok || m.UserID != userID {
		return StoredMistakeItem{}, ErrNotFound
	}
	m.Status = status
	m.ArchivedAt = archivedAt
	r.items[mistakeID] = m
	return m, nil
}
func (r *memMistakesRepo) ListActiveMistakesForReview(_ context.Context, userID uuid.UUID, _ MistakeFilter, limit int) ([]StoredMistakeItem, int, error) {
	out := make([]StoredMistakeItem, 0)
	for _, m := range r.items {
		if m.UserID == userID && m.Status == MistakeStatusActive {
			out = append(out, m)
		}
	}
	total := len(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}
func (r *memMistakesRepo) ApplyMistakeReviewResult(_ context.Context, mistakeID uuid.UUID, eval MistakeReviewEvaluation) error {
	m, ok := r.items[mistakeID]
	if !ok {
		return ErrNotFound
	}
	m.Status = eval.NewStatus
	m.ConsecutiveCorrectDays = eval.NewConsecutiveCorrectDays
	m.LastCorrectLocalDay = eval.NewLastCorrectLocalDay
	m.MasteredAt = eval.NewMasteredAt
	m.WrongCount = eval.NewWrongCount
	m.LastWrongAt = eval.NewLastWrongAt
	r.items[mistakeID] = m
	return nil
}
func (r *memMistakesRepo) ResolveSourcePayload(_ context.Context, item StoredMistakeItem, _ listening.MediaStorage) (ResolvedSourcePayload, bool, error) {
	p, ok := r.payloads[string(item.SourceType)+"|"+item.ItemKey]
	return p, ok, nil
}
func (r *memMistakesRepo) GetLessonQuestionLevel(context.Context, uuid.UUID) (string, error) {
	return "N5", nil
}
func (r *memMistakesRepo) GetMondaiAccuracyCounts(_ context.Context, userID uuid.UUID, levelCode string) ([]MondaiRawCount, error) {
	agg := make(map[MondaiType]*MondaiRawCount)
	for _, l := range r.logs {
		if l.UserID != userID {
			continue
		}
		if levelCode != "" && l.LevelCode != levelCode {
			continue
		}
		a, ok := agg[l.MondaiType]
		if !ok {
			a = &MondaiRawCount{Section: l.Section, MondaiType: l.MondaiType}
			agg[l.MondaiType] = a
		}
		a.TotalAnswers++
		if l.IsCorrect {
			a.CorrectAnswers++
		}
	}
	out := make([]MondaiRawCount, 0, len(agg))
	for _, v := range agg {
		out = append(out, *v)
	}
	return out, nil
}
func (r *memMistakesRepo) GetWeaknessRecommendations(context.Context, uuid.UUID, string) ([]WeaknessRecommendation, error) {
	return r.recs, nil
}

// --- Tests ---

func TestMistakeGraduationTwoDifferentLogicalDaysAndRollover(t *testing.T) {
	ctx := context.Background()
	repo := newMemMistakesRepo()
	act := &fakeActivityRecorder{}
	// 2026-07-01 10:00 WIB (03:00 UTC) -> logical day 2026-07-01
	now := time.Date(2026, 7, 1, 3, 0, 0, 0, time.UTC)
	svc := &mistakesService{
		repo:     repo,
		activity: act,
		clock:    func() time.Time { return now },
	}

	userID := uuid.New()
	qID := uuid.New()
	repo.payloads[string(SourceJLPTQuestion)+"|"+qID.String()] = ResolvedSourcePayload{
		PromptText:      "Pilih bacaan kanji",
		Options:         []MistakeReviewOption{{Index: 0, Label: "ごぜん"}, {Index: 1, Label: "ごご"}},
		CorrectIndex:    0,
		ExplanationHTML: "<p>午前 dibaca ごぜん</p>",
	}

	// Capture mistake
	if err := svc.RecordJLPTQuestionAnswer(ctx, userID, StoredQuestion{
		ID: qID, LevelCode: "N5", Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
	}, ContextMock, false); err != nil {
		t.Fatal(err)
	}
	list, _, err := svc.ListMistakes(ctx, userID, MistakeFilter{})
	if err != nil || len(list.Items) != 1 || list.Counts.Active != 1 {
		t.Fatalf("unexpected mistake list: %+v err=%v", list, err)
	}
	mID := list.Items[0].ID

	// Review #1 (Day 1, 10:00 WIB): correct -> 1/2, still active, +2 XP
	idx0 := int16(0)
	res1, err := svc.SubmitReviewAnswer(ctx, userID, mID, SubmitMistakeReviewRequest{SelectedIndex: &idx0})
	if err != nil || !res1.IsCorrect || res1.ConsecutiveCorrectDays != 1 || res1.Graduated || res1.Status != MistakeStatusActive || res1.XPAwarded != 2 {
		t.Fatalf("review 1 unexpected: %+v err=%v", res1, err)
	}

	// Review #2 (Day 2 03:30 WIB = 2026-07-01 20:30 UTC -> BEFORE 04:00 WIB rollover -> STILL 2026-07-01!):
	// MUST NOT graduate on the same logical day!
	now = time.Date(2026, 7, 1, 20, 30, 0, 0, time.UTC)
	res2, err := svc.SubmitReviewAnswer(ctx, userID, mID, SubmitMistakeReviewRequest{SelectedIndex: &idx0})
	if err != nil || !res2.SameDayRepeat || res2.ConsecutiveCorrectDays != 1 || res2.Graduated || res2.Status != MistakeStatusActive {
		t.Fatalf("pre-rollover same-day repeat should NOT graduate: %+v err=%v", res2, err)
	}

	// Review #3 (Day 2 04:05 WIB = 2026-07-01 21:05 UTC -> AFTER 04:00 WIB rollover -> logical day 2026-07-02!):
	// Wrong answer -> resets count to 0!
	now = time.Date(2026, 7, 1, 21, 5, 0, 0, time.UTC)
	idx1 := int16(1)
	res3, err := svc.SubmitReviewAnswer(ctx, userID, mID, SubmitMistakeReviewRequest{SelectedIndex: &idx1})
	if err != nil || res3.IsCorrect || res3.ConsecutiveCorrectDays != 0 || res3.Graduated || res3.Status != MistakeStatusActive {
		t.Fatalf("wrong answer should reset count to 0: %+v err=%v", res3, err)
	}

	// Review #4 (Day 2, correct -> 1/2) & Review #5 (Day 3, correct -> 2/2 -> GRADUATED to mastered!)
	res4, err := svc.SubmitReviewAnswer(ctx, userID, mID, SubmitMistakeReviewRequest{SelectedIndex: &idx0})
	if err != nil || res4.ConsecutiveCorrectDays != 1 || res4.Graduated {
		t.Fatalf("review 4 unexpected: %+v err=%v", res4, err)
	}
	now = now.Add(24 * time.Hour)
	res5, err := svc.SubmitReviewAnswer(ctx, userID, mID, SubmitMistakeReviewRequest{SelectedIndex: &idx0})
	if err != nil || !res5.Graduated || res5.ConsecutiveCorrectDays != 2 || res5.Status != MistakeStatusMastered {
		t.Fatalf("review 5 should graduate to mastered: %+v err=%v", res5, err)
	}

	// Archive & Unarchive
	archived, err := svc.ArchiveMistake(ctx, userID, mID)
	if err != nil || archived.Status != MistakeStatusArchived {
		t.Fatalf("archive failed: %+v err=%v", archived, err)
	}
	unarchived, err := svc.UnarchiveMistake(ctx, userID, mID)
	if err != nil || unarchived.Status != MistakeStatusActive {
		t.Fatalf("unarchive failed: %+v err=%v", unarchived, err)
	}
}

func TestAllFiveSourcesCaptureAndGrammarStarDeterministicReview(t *testing.T) {
	ctx := context.Background()
	repo := newMemMistakesRepo()
	now := time.Date(2026, 7, 5, 5, 0, 0, 0, time.UTC)
	svc := &mistakesService{repo: repo, clock: func() time.Time { return now }}
	userID := uuid.New()

	// 1. Lesson MC mistake
	lessonQID := uuid.New()
	_ = svc.RecordLessonMistake(ctx, userID, lessonQID)

	// 2. Choukai listening item (sokuji -> sokuji_outou telemetry + mistake)
	listenID := uuid.New()
	_ = svc.RecordListeningAnswer(ctx, userID, listenID, "N5", listening.ItemTypeSokuji, false)

	// 3. Dokkai reading question (correct ignored, wrong captured)
	readQ1, readQ2 := uuid.New(), uuid.New()
	_ = svc.RecordReadingAnswer(ctx, userID, readQ1, "N5", true)
	_ = svc.RecordReadingAnswer(ctx, userID, readQ2, "N5", false)

	// 4. Bunpou ★ deterministic window + capture + review
	gpID, exID := uuid.New(), uuid.New()
	tokens := []string{"弟は", "部屋で", "テレビを", "つけた", "まま", "寝てしまった。"}
	win, ok := grammar.ComputeStarWindow(tokens, "まま")
	if !ok || len(win.ExpectedTokens) != 4 || win.ExpectedTokens[win.StarPosition] != "まま" {
		t.Fatalf("ComputeStarWindow unexpected: %+v ok=%v", win, ok)
	}
	_ = svc.RecordGrammarStarAnswer(ctx, userID, gpID, exID, "N4", false)
	itemKey := gpID.String() + ":" + exID.String()
	repo.payloads[string(SourceGrammarStar)+"|"+itemKey] = ResolvedSourcePayload{
		PromptText:      "Susun kalimat",
		ExpectedTokens:  win.ExpectedTokens,
		ExplanationHTML: "<p>～たまま</p>",
		GrammarStar: &MistakeGrammarStarPayload{
			GrammarPointID: gpID,
			ExampleID:      exID,
			Prefix:         win.Prefix,
			Suffix:         win.Suffix,
			StarPosition:   win.StarPosition,
			PoolTokens:     DeterministicShuffleTokens(exID, win.ExpectedTokens),
		},
	}

	// Verify 4 active mistakes (lesson, choukai, dokkai wrong, bunpou_star)
	counts, _ := repo.GetMistakeCounts(ctx, userID)
	if counts.Active != 4 {
		t.Fatalf("expected 4 active mistakes across sources, got %+v", counts)
	}

	// Verify grammar_star review grades placed_tokens accurately
	starMistakeID := repo.byKey[userID.String()+"|"+string(SourceGrammarStar)+"|"+itemKey]
	res, err := svc.SubmitReviewAnswer(ctx, userID, starMistakeID, SubmitMistakeReviewRequest{
		PlacedTokens: win.ExpectedTokens,
	})
	if err != nil || !res.IsCorrect || len(res.ExpectedTokens) != 4 {
		t.Fatalf("grammar_star review failed: %+v err=%v", res, err)
	}
}

func TestWeaknessAnalysisThresholdAndRecommendations(t *testing.T) {
	counts := []MondaiRawCount{
		// Only 4 answers (< 5) -> sufficient_data MUST be false, excluded from weakest_mondai
		{Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi, TotalAnswers: 4, CorrectAnswers: 1},
		// 6 answers (>= 5), 50% -> included
		{Section: SectionBunpou, MondaiType: MondaiNarabekae, TotalAnswers: 6, CorrectAnswers: 3},
		// 5 answers (>= 5), 20% -> weakest #1
		{Section: SectionChoukai, MondaiType: MondaiSokujiOutou, TotalAnswers: 5, CorrectAnswers: 1},
	}
	recs := []WeaknessRecommendation{
		{MaterialType: "grammar_point", Title: "～たまま", WrongCount: 3, SRSSourceType: "grammar_topic", SRSEnrolled: false},
		{MaterialType: "kanji", Title: "危", WrongCount: 5, SRSSourceType: "kanji_set", SRSEnrolled: true},
	}

	data := BuildWeaknessAnalysis("N5", counts, recs)
	if data.MinAnswersThreshold != 5 || data.TotalLoggedAnswers != 15 {
		t.Fatalf("unexpected totals: %+v", data)
	}
	if len(data.WeakestMondai) != 2 {
		t.Fatalf("expected 2 mondai with >= 5 answers, got %d (%+v)", len(data.WeakestMondai), data.WeakestMondai)
	}
	if data.WeakestMondai[0].MondaiType != MondaiSokujiOutou || data.WeakestMondai[0].AccuracyPct != 20.0 {
		t.Fatalf("expected sokuji_outou (20%%) as weakest #1, got %+v", data.WeakestMondai[0])
	}
	if data.Recommendations[0].Title != "危" || data.Recommendations[0].WrongCount != 5 {
		t.Fatalf("expected recommendations sorted by wrong_count DESC, got %+v", data.Recommendations)
	}
}

func TestMistakeReviewHTTPZeroLeakageAndStrictJSON(t *testing.T) {
	repo := newMemMistakesRepo()
	svc := &mistakesService{repo: repo, clock: time.Now}
	userID := uuid.New()
	qID := uuid.New()
	repo.payloads[string(SourceJLPTQuestion)+"|"+qID.String()] = ResolvedSourcePayload{
		PromptText:      "Test prompt",
		Options:         []MistakeReviewOption{{Index: 0, Label: "A"}, {Index: 1, Label: "B"}},
		CorrectIndex:    1,
		ExplanationHTML: "<p>Secret explanation</p>",
		AudioScript:     []listening.ScriptTurn{{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "Secret script"}},
	}
	_ = svc.RecordJLPTQuestionAnswer(t.Context(), userID, StoredQuestion{
		ID: qID, LevelCode: "N5", Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi,
	}, ContextMock, false)
	mID := repo.byKey[userID.String()+"|"+string(SourceJLPTQuestion)+"|"+qID.String()]

	app := fiber.New()
	h := NewHandler(nil, stubMiddleware{userID: userID, role: "User"})
	h.RegisterMistakeRoutes(app, svc)

	// GET /api/v1/jlpt/mistakes/review must NOT leak correct_index, explanation_html, or audio_script
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/v1/jlpt/mistakes/review", nil))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("GET review failed: status=%d err=%v", res.StatusCode, err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(res.Body)
	raw := buf.String()
	if strings.Contains(raw, "correct_index") || strings.Contains(raw, "Secret explanation") || strings.Contains(raw, "Secret script") {
		t.Fatalf("SECURITY VIOLATION: mistake review leaked answer/explanation/script: %s", raw)
	}
	var env Envelope[MistakeReviewSessionData]
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil || len(env.Data.Items) != 1 {
		t.Fatalf("unexpected review response: %s", raw)
	}

	// POST /api/v1/jlpt/mistakes/:id/review rejects unknown fields
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/jlpt/mistakes/"+mID.String()+"/review", strings.NewReader(`{"selected_index":1,"extra":true}`))
	badReq.Header.Set("Content-Type", "application/json")
	res, err = app.Test(badReq)
	if err != nil || res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown JSON field, got %d err=%v", res.StatusCode, err)
	}
}
