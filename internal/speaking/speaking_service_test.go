package speaking

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/speech"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type mockSpeakingRepo struct {
	timezones map[uuid.UUID]string
	levels    []LevelRow
	usage     map[string]int
	scores    map[string]BestScoreRow
	kotoba    []KotobaShadowingRow
	grammar   []GrammarShadowingRow
	reading   []ReadingShadowingRow
	listening []ListeningShadowingRow
}

func newMockSpeakingRepo() *mockSpeakingRepo {
	return &mockSpeakingRepo{
		timezones: make(map[uuid.UUID]string),
		levels: []LevelRow{
			{ID: uuid.New(), Code: "N5"},
			{ID: uuid.New(), Code: "N4"},
			{ID: uuid.New(), Code: "N3"},
			{ID: uuid.New(), Code: "N2"},
			{ID: uuid.New(), Code: "N1"},
		},
		usage:  make(map[string]int),
		scores: make(map[string]BestScoreRow),
	}
}

func (m *mockSpeakingRepo) UseTx(pgx.Tx) Repository { return m }

func (m *mockSpeakingRepo) GetUserTimezone(_ context.Context, userID uuid.UUID) (string, error) {
	tz, ok := m.timezones[userID]
	if !ok {
		return "", utils.ErrUserNotFound
	}
	return tz, nil
}

func (m *mockSpeakingRepo) ListLevels(context.Context) ([]LevelRow, error) {
	return m.levels, nil
}

func (m *mockSpeakingRepo) ResolveLevelID(_ context.Context, code string) (uuid.UUID, error) {
	for _, lvl := range m.levels {
		if lvl.Code == code {
			return lvl.ID, nil
		}
	}
	return uuid.Nil, FieldErrors{"level": "Level JLPT tidak ditemukan."}
}

func usageKey(userID uuid.UUID, localDay time.Time) string {
	return userID.String() + "|" + localDay.Format("2006-01-02")
}

func (m *mockSpeakingRepo) GetDailyUsage(_ context.Context, userID uuid.UUID, localDay time.Time) (int, error) {
	return m.usage[usageKey(userID, localDay)], nil
}

func (m *mockSpeakingRepo) IncrementDailyUsageIfUnderLimit(_ context.Context, userID uuid.UUID, localDay time.Time, limit int) (int, error) {
	k := usageKey(userID, localDay)
	cur := m.usage[k]
	if cur >= limit {
		return 0, ErrQuotaExceeded
	}
	cur++
	m.usage[k] = cur
	return cur, nil
}

func (m *mockSpeakingRepo) UpsertBestScore(
	_ context.Context,
	userID uuid.UUID,
	sourceType SourceType,
	itemKey string,
	_ *uuid.UUID,
	overall, accuracy, fluency, completeness float64,
) (BestScoreRow, bool, error) {
	k := userID.String() + "|" + scoreMapKey(sourceType, itemKey)
	existing, ok := m.scores[k]
	if !ok {
		row := BestScoreRow{
			SourceType:            sourceType,
			ItemKey:               itemKey,
			BestOverallScore:      overall,
			BestAccuracyScore:     accuracy,
			BestFluencyScore:      fluency,
			BestCompletenessScore: completeness,
			AttemptsCount:         1,
		}
		m.scores[k] = row
		return row, true, nil
	}
	existingOverall := roundScore(existing.BestOverallScore)
	isNewBest := roundScore(overall) > existingOverall
	if isNewBest {
		existing.BestOverallScore = roundScore(overall)
		existing.BestAccuracyScore = roundScore(accuracy)
		existing.BestFluencyScore = roundScore(fluency)
		existing.BestCompletenessScore = roundScore(completeness)
	}
	existing.AttemptsCount++
	m.scores[k] = existing
	return existing, isNewBest, nil
}

func (m *mockSpeakingRepo) ListBestScoresMap(_ context.Context, userID uuid.UUID, sourceFilter string) (map[string]BestScoreRow, error) {
	out := make(map[string]BestScoreRow)
	prefix := userID.String() + "|"
	for k, v := range m.scores {
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			if sourceFilter != "" && sourceFilter != "all" && string(v.SourceType) != sourceFilter {
				continue
			}
			out[scoreMapKey(v.SourceType, v.ItemKey)] = v
		}
	}
	return out, nil
}

func (m *mockSpeakingRepo) hasLevel(levelIDs []uuid.UUID, code string) bool {
	allowedCodes := make(map[string]bool)
	for _, id := range levelIDs {
		for _, lvl := range m.levels {
			if lvl.ID == id {
				allowedCodes[lvl.Code] = true
			}
		}
	}
	return allowedCodes[code]
}

func (m *mockSpeakingRepo) ListKotobaShadowingSources(_ context.Context, levelIDs []uuid.UUID) ([]KotobaShadowingRow, error) {
	out := make([]KotobaShadowingRow, 0)
	for _, r := range m.kotoba {
		if m.hasLevel(levelIDs, r.LevelCode) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *mockSpeakingRepo) ListGrammarShadowingSources(_ context.Context, levelIDs []uuid.UUID) ([]GrammarShadowingRow, error) {
	out := make([]GrammarShadowingRow, 0)
	for _, r := range m.grammar {
		if m.hasLevel(levelIDs, r.LevelCode) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *mockSpeakingRepo) ListReadingShadowingSources(_ context.Context, levelIDs []uuid.UUID) ([]ReadingShadowingRow, error) {
	out := make([]ReadingShadowingRow, 0)
	for _, r := range m.reading {
		if m.hasLevel(levelIDs, r.LevelCode) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *mockSpeakingRepo) ListListeningShadowingSources(_ context.Context, levelIDs []uuid.UUID) ([]ListeningShadowingRow, error) {
	out := make([]ListeningShadowingRow, 0)
	for _, r := range m.listening {
		if m.hasLevel(levelIDs, r.LevelCode) {
			out = append(out, r)
		}
	}
	return out, nil
}

type mockTokenExchanger struct {
	data  speech.TokenData
	err   error
	calls int
}

func (m *mockTokenExchanger) ExchangeToken(context.Context) (speech.TokenData, error) {
	m.calls++
	return m.data, m.err
}

type mockActivityRecorder struct {
	seenKeys map[string]bool
	lastKey  string
	todayXP  int
	streak   int
}

func newMockActivityRecorder() *mockActivityRecorder {
	return &mockActivityRecorder{seenKeys: make(map[string]bool)}
}

func (m *mockActivityRecorder) Record(_ context.Context, in activity.RecordInput) (activity.RecordResult, error) {
	localDay, _, _ := activity.LocalDay(in.OccurredAt, "Asia/Jakarta")
	fullKey := in.IdempotencyKey + ":" + localDay.Format("2006-01-02")
	m.lastKey = fullKey
	if m.seenKeys[fullKey] {
		return activity.RecordResult{
			Recorded:      false,
			XPAwarded:     0,
			TodayXP:       m.todayXP,
			DailyXPGoal:   20,
			CurrentStreak: m.streak,
		}, nil
	}
	m.seenKeys[fullKey] = true
	m.todayXP += int(in.XP)
	if m.streak == 0 {
		m.streak = 1
	}
	return activity.RecordResult{
		Recorded:      true,
		XPAwarded:     in.XP,
		TodayXP:       m.todayXP,
		DailyXPGoal:   20,
		CurrentStreak: m.streak,
	}, nil
}

type mockMediaURLBuilder struct{ enabled bool }

func (m mockMediaURLBuilder) Enabled() bool { return m.enabled }
func (m mockMediaURLBuilder) PublicURL(bucket, path string) string {
	return "https://cdn.example.test/" + bucket + "/" + path
}

type denyLevelChecker struct{ denied map[uuid.UUID]bool }

func (d denyLevelChecker) CanAccessLevel(_ context.Context, _, levelID uuid.UUID) (bool, error) {
	return !d.denied[levelID], nil
}

func TestRecordResultValidation(t *testing.T) {
	req := RecordResultRequest{
		SourceType:        "invalid",
		ItemKey:           "has space",
		Level:             "N9",
		ReferenceText:     "",
		DurationMs:        16000,
		OverallScore:      101,
		AccuracyScore:     -1,
		FluencyScore:      math.NaN(),
		CompletenessScore: math.Inf(1),
	}
	err := req.Validate(15)
	var fe FieldErrors
	if !errors.As(err, &fe) {
		t.Fatalf("expected FieldErrors, got %v", err)
	}
	for _, key := range []string{
		"source_type", "item_key", "level", "reference_text", "duration_ms",
		"overall_score", "accuracy_score", "fluency_score", "completeness_score",
	} {
		if fe[key] == "" {
			t.Fatalf("expected field error for %q, got %+v", key, fe)
		}
	}
}

func TestQuotaTokenResultBestScoreAndXPIdempotency(t *testing.T) {
	repo := newMockSpeakingRepo()
	userID := uuid.New()
	repo.timezones[userID] = "Asia/Jakarta"

	act := newMockActivityRecorder()
	toks := &mockTokenExchanger{
		data: speech.TokenData{
			Token:     "azure-sts-token",
			Region:    "southeastasia",
			ExpiresAt: time.Date(2026, 5, 10, 20, 39, 0, 0, time.UTC),
		},
	}

	// 2026-05-10 20:30 UTC = 2026-05-11 03:30 WIB -> local_day 2026-05-10 (04:00 rollover)
	now := time.Date(2026, 5, 10, 20, 30, 0, 0, time.UTC)
	svc := &service{
		repo:           repo,
		activity:       act,
		tokens:         toks,
		levelAccess:    AllowAllLevelAccess{},
		dailyLimit:     2,
		maxDurationSec: 15,
		clock:          func() time.Time { return now },
	}

	// 1. Quota starts at 0/2 on 2026-05-10
	q, err := svc.GetQuota(context.Background(), userID)
	if err != nil || q.DailyLimit != 2 || q.UsedToday != 0 || q.Remaining != 2 || q.MaxDurationSeconds != 15 || q.LocalDay != "2026-05-10" {
		t.Fatalf("unexpected initial quota: %+v err=%v", q, err)
	}

	// 2. Issue assessment token succeeds and reuses TokenExchanger
	at, err := svc.IssueAssessmentToken(context.Background(), userID)
	if err != nil || at.Token != "azure-sts-token" || at.Region != "southeastasia" || at.Quota.Remaining != 2 || toks.calls != 1 {
		t.Fatalf("unexpected assessment token: %+v calls=%d err=%v", at, toks.calls, err)
	}

	// 3. First RecordResult -> is_new_best=true, attempts=1, used=1/2, +2 XP, exact idempotency key
	itemKey := "word:" + uuid.NewString()
	r1, err := svc.RecordResult(context.Background(), userID, RecordResultRequest{
		SourceType:        SourceTypeKotoba,
		ItemKey:           itemKey,
		Level:             "N5",
		ReferenceText:     "おはようございます",
		DurationMs:        2400,
		OverallScore:      82.5,
		AccuracyScore:     84,
		FluencyScore:      80,
		CompletenessScore: 85,
	})
	if err != nil {
		t.Fatalf("first RecordResult error: %v", err)
	}
	if !r1.IsNewBest || r1.BestOverallScore != 82.5 || r1.BestAccuracyScore != 84 || r1.AttemptsCount != 1 || r1.Quota.UsedToday != 1 || r1.Quota.Remaining != 1 || r1.XPAwarded != 2 {
		t.Fatalf("unexpected r1: %+v", r1)
	}
	wantKey := "speaking_practice:kotoba:" + itemKey + ":2026-05-10"
	if act.lastKey != wantKey {
		t.Fatalf("idempotency key = %q, want %q", act.lastKey, wantKey)
	}

	// 4. Lower score same day -> keeps best 82.5 (is_new_best=false), attempts=2, used=2/2, 0 extra XP
	r2, err := svc.RecordResult(context.Background(), userID, RecordResultRequest{
		SourceType:        SourceTypeKotoba,
		ItemKey:           itemKey,
		Level:             "N5",
		ReferenceText:     "おはようございます",
		DurationMs:        2200,
		OverallScore:      70,
		AccuracyScore:     70,
		FluencyScore:      70,
		CompletenessScore: 70,
	})
	if err != nil {
		t.Fatalf("second RecordResult error: %v", err)
	}
	if r2.IsNewBest || r2.BestOverallScore != 82.5 || r2.BestAccuracyScore != 84 || r2.AttemptsCount != 2 || r2.Quota.UsedToday != 2 || r2.Quota.Remaining != 0 || r2.XPAwarded != 0 {
		t.Fatalf("unexpected r2: %+v", r2)
	}

	// 5. Quota exhausted (2/2) -> both IssueAssessmentToken and RecordResult return ErrQuotaExceeded (and TokenExchanger is NOT called)
	if _, err := svc.IssueAssessmentToken(context.Background(), userID); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded on IssueAssessmentToken, got %v", err)
	}
	if toks.calls != 1 {
		t.Fatalf("TokenExchanger must not be called when quota is exhausted; calls=%d", toks.calls)
	}
	if _, err := svc.RecordResult(context.Background(), userID, RecordResultRequest{
		SourceType: SourceTypeKotoba, ItemKey: itemKey, ReferenceText: "おはようございます", DurationMs: 1000, OverallScore: 95,
	}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded on RecordResult, got %v", err)
	}

	// 6. After 04:00 WIB rollover (2026-05-10 21:00 UTC = 2026-05-11 04:00 WIB) -> quota resets to 0/2, higher score updates best & awards +2 XP
	now = time.Date(2026, 5, 10, 21, 0, 0, 0, time.UTC)
	r3, err := svc.RecordResult(context.Background(), userID, RecordResultRequest{
		SourceType:        SourceTypeKotoba,
		ItemKey:           itemKey,
		Level:             "N5",
		ReferenceText:     "おはようございます",
		DurationMs:        2500,
		OverallScore:      93.25,
		AccuracyScore:     95,
		FluencyScore:      91,
		CompletenessScore: 94,
	})
	if err != nil {
		t.Fatalf("post-rollover RecordResult error: %v", err)
	}
	if !r3.IsNewBest || r3.BestOverallScore != 93.25 || r3.BestAccuracyScore != 95 || r3.AttemptsCount != 3 || r3.Quota.LocalDay != "2026-05-11" || r3.Quota.UsedToday != 1 || r3.XPAwarded != 2 {
		t.Fatalf("unexpected r3: %+v", r3)
	}
}

func TestListShadowingDeckAggregationLevelAccessAndPagination(t *testing.T) {
	repo := newMockSpeakingRepo()
	userID := uuid.New()
	vocabID := uuid.New()
	grammarExID := uuid.New()
	readingID := uuid.New()
	listeningItemID := uuid.New()

	repo.kotoba = []KotobaShadowingRow{{
		VocabID:           vocabID,
		LevelCode:         "N5",
		TopicTitle:        "Salam",
		Kanji:             "水",
		Hiragana:          "みず",
		FuriganaJSON:      []byte(`[{"text":"水","reading":"みず"}]`),
		Translation:       "air",
		ExampleJapanese:   "水を飲みます。",
		ExampleIndonesian: "Minum air.",
	}}
	repo.grammar = []GrammarShadowingRow{{
		ExampleID:    grammarExID,
		LevelCode:    "N5",
		Pattern:      "〜てもいい",
		MeaningShort: "boleh",
		Japanese:     "ここに座ってもいいですか。",
		FuriganaJSON: []byte(`[{"text":"ここに"},{"text":"座","reading":"すわ"},{"text":"ってもいいですか。"}]`),
		Indonesian:   "Bolehkah saya duduk di sini?",
	}}
	repo.reading = []ReadingShadowingRow{{
		ReadingID:        readingID,
		LevelCode:        "N4",
		Title:            "Pagi di Tokyo",
		AnnotationJSON:   []byte(`{"paragraphs":[{"index":0,"sentences":[{"text":"朝ごはんを食べます。","tokens":[{"surface":"朝","reading":"あさ"},{"surface":"ごはん","reading":"ごはん"},{"surface":"を食べます。","reading":""}]}]}]}`),
		TranslationsJSON: []byte(`["Saya makan sarapan."]`),
	}}
	repo.listening = []ListeningShadowingRow{{
		ItemID:          listeningItemID,
		LevelCode:       "N5",
		SetTitle:        "Kadai N5",
		ScriptJSON:      []byte(`[{"speaker":"女","voice":"ja-JP-NanamiNeural","text":"駅はどこですか。","furigana":[{"text":"駅","reading":"えき"},{"text":"はどこですか。"}],"pause_ms":500}]`),
		AudioBucket:     "choukai-audio",
		AudioObjectPath: "audio/set/item.mp3",
	}}

	// Seed a best score for kotoba word
	repo.scores[userID.String()+"|"+scoreMapKey(SourceTypeKotoba, "word:"+vocabID.String())] = BestScoreRow{
		SourceType:       SourceTypeKotoba,
		ItemKey:          "word:" + vocabID.String(),
		BestOverallScore: 91.5,
		AttemptsCount:    3,
	}

	// Lock N4 to verify LevelAccessChecker gating
	n4ID := repo.levels[1].ID
	svc := NewService(nil, repo, nil, nil, denyLevelChecker{denied: map[uuid.UUID]bool{n4ID: true}}, mockMediaURLBuilder{enabled: true}, 50, 15)

	// Explicitly requesting locked level N4 -> ErrLevelAccessRequired (403)
	if _, _, err := svc.ListShadowingDeck(context.Background(), userID, ShadowingFilter{Level: "N4"}); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("expected ErrLevelAccessRequired for locked N4, got %v", err)
	}

	// All accessible levels -> excludes N4 reading, includes 2 kotoba + 1 grammar + 1 listening = 4 items
	items, meta, err := svc.ListShadowingDeck(context.Background(), userID, ShadowingFilter{
		Pagination: utils.PaginationParams{Page: 1, Limit: 2, Paginated: true},
	})
	if err != nil {
		t.Fatalf("ListShadowingDeck error: %v", err)
	}
	if meta.Total != 4 || meta.TotalPages != 2 || len(items) != 2 {
		t.Fatalf("unexpected pagination: len=%d meta=%+v", len(items), meta)
	}
	if items[0].SourceType != SourceTypeKotoba || items[0].ItemKey != "word:"+vocabID.String() || items[0].AudioURL != "" || items[0].BestOverallScore == nil || *items[0].BestOverallScore != 91.5 || items[0].AttemptsCount != 3 {
		t.Fatalf("unexpected item[0]: %+v", items[0])
	}
	if items[1].SourceType != SourceTypeKotoba || items[1].ItemKey != "example:"+vocabID.String() {
		t.Fatalf("unexpected item[1]: %+v", items[1])
	}

	// Unlock all levels and filter source=reading -> returns reading sentence with furigana & translation
	svcAll := NewService(nil, repo, nil, nil, AllowAllLevelAccess{}, mockMediaURLBuilder{enabled: true}, 50, 15)
	readItems, readMeta, err := svcAll.ListShadowingDeck(context.Background(), userID, ShadowingFilter{Source: "reading"})
	if err != nil || readMeta.Total != 1 || len(readItems) != 1 {
		t.Fatalf("reading shadowing mismatch: len=%d meta=%+v err=%v", len(readItems), readMeta, err)
	}
	if readItems[0].ItemKey != "sentence:"+readingID.String()+":0:0" || readItems[0].TranslationID != "Saya makan sarapan." || len(readItems[0].Furigana) != 3 || readItems[0].Furigana[0].Reading != "あさ" || readItems[0].Furigana[1].Reading != "" {
		t.Fatalf("unexpected reading shadowing item: %+v", readItems[0])
	}

	// Filter source=listening -> includes audio_url
	listenItems, _, err := svcAll.ListShadowingDeck(context.Background(), userID, ShadowingFilter{Source: "listening"})
	if err != nil || len(listenItems) != 1 || listenItems[0].ItemKey != "turn:"+listeningItemID.String()+":0" || listenItems[0].AudioURL == "" {
		t.Fatalf("unexpected listening shadowing item: %+v err=%v", listenItems, err)
	}

	// RecordResult blocks inactive/denied level and does not consume quota
	repo.timezones[userID] = "Asia/Jakarta"
	if _, err := svc.RecordResult(context.Background(), userID, RecordResultRequest{
		SourceType:        SourceTypeReading,
		ItemKey:           "sentence:" + readingID.String() + ":0:0",
		Level:             "N4",
		ReferenceText:     "朝ごはんを食べます。",
		DurationMs:        1200,
		OverallScore:      85,
		AccuracyScore:     85,
		FluencyScore:      85,
		CompletenessScore: 85,
	}); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("RecordResult for locked N4 expected ErrLevelAccessRequired, got %v", err)
	}
	quota, err := svc.GetQuota(context.Background(), userID)
	if err != nil || quota.UsedToday != 0 {
		t.Fatalf("denied RecordResult must not consume daily quota: quota=%+v err=%v", quota, err)
	}
}
