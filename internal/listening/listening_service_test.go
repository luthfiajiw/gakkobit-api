package listening

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/activity"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type mockTTS struct {
	enabled bool
	calls   []string
	err     error
}

func (m *mockTTS) Enabled() bool { return m.enabled }
func (m *mockTTS) RenderSSML(_ context.Context, ssml string) ([]byte, error) {
	m.calls = append(m.calls, ssml)
	if m.err != nil {
		return nil, m.err
	}
	return []byte("ID3-mock-mp3-data"), nil
}

type mockStorage struct {
	enabled bool
	uploads []string
	err     error
}

func (m *mockStorage) Enabled() bool { return m.enabled }
func (m *mockStorage) Upload(_ context.Context, bucket, path, _ string, _ io.Reader) error {
	if m.err != nil {
		return m.err
	}
	m.uploads = append(m.uploads, bucket+"/"+path)
	return nil
}
func (m *mockStorage) PublicURL(bucket, path string) string {
	return "https://storage.test/storage/v1/object/public/" + bucket + "/" + path
}

type mockActivityRecorder struct {
	recorded map[string]bool
	todayXP  int
	streak   int
	inputs   []activity.RecordInput
}

func newMockActivityRecorder() *mockActivityRecorder {
	return &mockActivityRecorder{recorded: make(map[string]bool), streak: 1}
}

func (m *mockActivityRecorder) Record(_ context.Context, in activity.RecordInput) (activity.RecordResult, error) {
	m.inputs = append(m.inputs, in)
	key := in.Kind + ":" + in.RefID.String() + ":" + in.OccurredAt.UTC().Format("2006-01-02")
	if m.recorded[key] {
		return activity.RecordResult{Recorded: false, XPAwarded: 0, TodayXP: m.todayXP, DailyXPGoal: 20, CurrentStreak: m.streak}, nil
	}
	m.recorded[key] = true
	m.todayXP += int(in.XP)
	return activity.RecordResult{Recorded: true, XPAwarded: in.XP, TodayXP: m.todayXP, DailyXPGoal: 20, CurrentStreak: m.streak}, nil
}

type mockListeningRepo struct {
	levelByCode map[string]uuid.UUID
	media       map[uuid.UUID]MediaRef
	sets        map[uuid.UUID]AdminSetSummary
	items       map[uuid.UUID][]StoredItem
	attempts    map[uuid.UUID]AttemptRow
	answers     map[uuid.UUID]map[uuid.UUID]AnswerRow
}

func newMockListeningRepo() *mockListeningRepo {
	return &mockListeningRepo{
		levelByCode: map[string]uuid.UUID{"N5": uuid.MustParse("11111111-1111-1111-1111-111111111115")},
		media:       make(map[uuid.UUID]MediaRef),
		sets:        make(map[uuid.UUID]AdminSetSummary),
		items:       make(map[uuid.UUID][]StoredItem),
		attempts:    make(map[uuid.UUID]AttemptRow),
		answers:     make(map[uuid.UUID]map[uuid.UUID]AnswerRow),
	}
}

func (m *mockListeningRepo) UseTx(pgx.Tx) Repository                            { return m }
func (m *mockListeningRepo) GetUserTimezone(context.Context, uuid.UUID) (string, error) { return "Asia/Jakarta", nil }
func (m *mockListeningRepo) ResolveLevelID(_ context.Context, code string, levelID *uuid.UUID) (uuid.UUID, error) {
	if code != "" {
		if id, ok := m.levelByCode[code]; ok {
			return id, nil
		}
		return uuid.Nil, FieldErrors{"level": "Level belum tersedia."}
	}
	if levelID != nil {
		return *levelID, nil
	}
	return uuid.Nil, FieldErrors{"level": "Level wajib."}
}
func (m *mockListeningRepo) InsertMedia(_ context.Context, med Media) error {
	m.media[med.ID] = MediaRef{ID: med.ID, Kind: med.Kind, Bucket: med.Bucket, ObjectPath: med.ObjectPath}
	return nil
}
func (m *mockListeningRepo) GetMediaMap(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]MediaRef, error) {
	out := make(map[uuid.UUID]MediaRef)
	for _, id := range ids {
		if ref, ok := m.media[id]; ok {
			out[id] = ref
		}
	}
	return out, nil
}
func (m *mockListeningRepo) ListStudentSetsPaginated(_ context.Context, _ uuid.UUID, _ time.Time, f SetFilter) ([]StudentSetSummary, int, error) {
	out := make([]StudentSetSummary, 0)
	for _, s := range m.sets {
		if !s.IsPublished {
			continue
		}
		if f.Level != "" && s.Level != f.Level {
			continue
		}
		out = append(out, StudentSetSummary{
			ID: s.ID, Title: s.Title, Description: s.Description, Level: s.Level, ItemType: s.ItemType, OrderIndex: s.OrderIndex, ItemCount: s.ItemCount, levelID: s.LevelID,
		})
	}
	return out, len(out), nil
}
func (m *mockListeningRepo) GetStudentSetOverview(_ context.Context, _ uuid.UUID, _ time.Time, id uuid.UUID) (StudentSetOverview, uuid.UUID, error) {
	s, ok := m.sets[id]
	if !ok || !s.IsPublished {
		return StudentSetOverview{}, uuid.Nil, ErrSetNotFound
	}
	return StudentSetOverview{
		StudentSetSummary: StudentSetSummary{
			ID: s.ID, Title: s.Title, Description: s.Description, Level: s.Level, ItemType: s.ItemType, OrderIndex: s.OrderIndex, ItemCount: len(m.items[id]), levelID: s.LevelID,
		},
	}, s.LevelID, nil
}
func (m *mockListeningRepo) ListItemsBySetID(_ context.Context, setID uuid.UUID) ([]StoredItem, error) {
	items := m.items[setID]
	out := make([]StoredItem, len(items))
	copy(out, items)
	return out, nil
}
func (m *mockListeningRepo) CreateAttempt(_ context.Context, id, userID, setID uuid.UUID, mode AttemptMode, totalItems int, startedAt time.Time) error {
	s := m.sets[setID]
	m.attempts[id] = AttemptRow{
		ID: id, UserID: userID, SetID: setID, LevelID: s.LevelID, SetTitle: s.Title, SetLevel: s.Level, SetItemType: s.ItemType,
		Mode: mode, TotalItems: totalItems, StartedAt: startedAt,
	}
	m.answers[id] = make(map[uuid.UUID]AnswerRow)
	return nil
}
func (m *mockListeningRepo) GetAttempt(_ context.Context, attemptID, userID uuid.UUID) (AttemptRow, error) {
	a, ok := m.attempts[attemptID]
	if !ok || a.UserID != userID {
		return AttemptRow{}, ErrAttemptNotFound
	}
	return a, nil
}
func (m *mockListeningRepo) LockAttemptForUpdate(ctx context.Context, attemptID, userID uuid.UUID) (AttemptRow, error) {
	return m.GetAttempt(ctx, attemptID, userID)
}
func (m *mockListeningRepo) UpsertAnswer(_ context.Context, attemptID, itemID uuid.UUID, selectedIndex int16, isCorrect bool) error {
	if m.answers[attemptID] == nil {
		m.answers[attemptID] = make(map[uuid.UUID]AnswerRow)
	}
	m.answers[attemptID][itemID] = AnswerRow{ItemID: itemID, SelectedIndex: selectedIndex, IsCorrect: isCorrect}
	return nil
}
func (m *mockListeningRepo) ListAnswersByAttemptID(_ context.Context, attemptID uuid.UUID) ([]AnswerRow, error) {
	out := make([]AnswerRow, 0, len(m.answers[attemptID]))
	for _, a := range m.answers[attemptID] {
		out = append(out, a)
	}
	return out, nil
}
func (m *mockListeningRepo) FinalizeAttempt(_ context.Context, attemptID uuid.UUID, correctCount int, scorePercent float64, submittedAt time.Time) error {
	a := m.attempts[attemptID]
	a.CorrectCount = correctCount
	a.ScorePercent = scorePercent
	t := submittedAt
	a.SubmittedAt = &t
	m.attempts[attemptID] = a
	return nil
}
func (m *mockListeningRepo) ListAdminSetsPaginated(context.Context, SetFilter) ([]AdminSetSummary, int, error) {
	return make([]AdminSetSummary, 0), 0, nil
}
func (m *mockListeningRepo) GetAdminSetSummary(_ context.Context, id uuid.UUID) (AdminSetSummary, error) {
	s, ok := m.sets[id]
	if !ok {
		return AdminSetSummary{}, ErrSetNotFound
	}
	return s, nil
}
func (m *mockListeningRepo) LockSetVersion(_ context.Context, id uuid.UUID) (int, error) {
	s, ok := m.sets[id]
	if !ok {
		return 0, ErrSetNotFound
	}
	return s.Version, nil
}
func (m *mockListeningRepo) CreateSetAndItems(_ context.Context, id, levelID uuid.UUID, in SetInput, items []StoredItem) error {
	m.sets[id] = AdminSetSummary{
		ID: id, Title: in.Title, Description: in.Description, Level: in.Level, LevelID: levelID,
		ItemType: in.ItemType, OrderIndex: in.OrderIndex, ItemCount: len(items), IsPublished: in.IsPublished, Version: 1,
	}
	m.items[id] = items
	return nil
}
func (m *mockListeningRepo) UpdateSetAndItems(_ context.Context, id, levelID uuid.UUID, in SetInput, items []StoredItem) error {
	s := m.sets[id]
	if s.Version != in.Version {
		return ErrConflict
	}
	s.Title = in.Title
	s.Description = in.Description
	s.Level = in.Level
	s.LevelID = levelID
	s.ItemType = in.ItemType
	s.OrderIndex = in.OrderIndex
	s.ItemCount = len(items)
	s.IsPublished = in.IsPublished
	s.Version++
	m.sets[id] = s
	m.items[id] = items
	return nil
}
func (m *mockListeningRepo) UpdateItemAudio(_ context.Context, itemID uuid.UUID, scriptHash string, audioMediaID *uuid.UUID, options []StoredOption) error {
	for setID, list := range m.items {
		for i := range list {
			if list[i].ID == itemID {
				list[i].ScriptHash = scriptHash
				list[i].AudioMediaID = audioMediaID
				list[i].Options = options
				m.items[setID] = list
				return nil
			}
		}
	}
	return nil
}
func (m *mockListeningRepo) DeleteSet(_ context.Context, id uuid.UUID) error {
	if _, ok := m.sets[id]; !ok {
		return ErrSetNotFound
	}
	delete(m.sets, id)
	delete(m.items, id)
	return nil
}

func TestSSMLAndScriptHash(t *testing.T) {
	turns := []ScriptTurn{
		{Speaker: "Narator", Voice: "ja-JP-NanamiNeural", Text: "1番 & <test>", PauseMs: 500},
		{Speaker: "Pria", Voice: "ja-JP-KeitaNeural", Text: "こんにちは。", PauseMs: 0},
	}
	ssml, err := BuildSSML(turns)
	if err != nil {
		t.Fatalf("BuildSSML() error = %v", err)
	}
	if !strings.Contains(ssml, `&amp; &lt;test&gt;`) || !strings.Contains(ssml, `<break time="500ms"/>`) || !strings.Contains(ssml, `ja-JP-KeitaNeural`) {
		t.Fatalf("unexpected SSML output: %s", ssml)
	}

	// Changing speaker label or furigana must NOT change script hash; changing text MUST change it
	h1 := ComputeScriptHash(turns)
	turnsSameSpeech := []ScriptTurn{
		{Speaker: "Pengumuman", Voice: "ja-JP-NanamiNeural", Text: "1番 & <test>", Furigana: []Furigana{{Text: "1番"}}, PauseMs: 500},
		{Speaker: "Budi", Voice: "ja-JP-KeitaNeural", Text: "こんにちは。", PauseMs: 0},
	}
	if h2 := ComputeScriptHash(turnsSameSpeech); h1 != h2 {
		t.Fatalf("speaker/furigana edit changed script hash: %s != %s", h1, h2)
	}
	turnsChanged := []ScriptTurn{
		{Speaker: "Narator", Voice: "ja-JP-NanamiNeural", Text: "2番", PauseMs: 500},
		{Speaker: "Pria", Voice: "ja-JP-KeitaNeural", Text: "こんにちは。", PauseMs: 0},
	}
	if h3 := ComputeScriptHash(turnsChanged); h1 == h3 {
		t.Fatal("text change did not change script hash")
	}

	// Unsupported voice rejected
	if _, err := BuildSSML([]ScriptTurn{{Voice: "en-US-JennyNeural", Text: "Hi"}}); err == nil {
		t.Fatal("expected unsupported voice error")
	}
}

func TestListeningRenderOnceHashCachingAndDisabled503(t *testing.T) {
	repo := newMockListeningRepo()
	adminID := uuid.New()

	// 1. Draft save succeeds WITHOUT Azure/Supabase credentials, while publish returns 503 ErrServiceUnavailable
	disabledSvc := NewService(nil, repo, nil, nil, &mockTTS{enabled: false}, &mockStorage{enabled: false}, "choukai-audio", "choukai-images")
	draftIn := SetInput{
		Title:       "Sokuji N5",
		Level:       "N5",
		ItemType:    ItemTypeSokuji,
		OrderIndex:  1,
		IsPublished: false,
		Items: []ItemInput{
			{
				PromptText: "Pilih respons yang tepat.",
				Script:     []ScriptTurn{{Speaker: "Wanita", Voice: "ja-JP-NanamiNeural", Text: "おはようございます。", PauseMs: 300}},
				Options: []OptionInput{
					{Label: "1", ScriptText: "おはようございます。", Voice: "ja-JP-KeitaNeural"},
					{Label: "2", ScriptText: "おやすみなさい。", Voice: "ja-JP-KeitaNeural"},
				},
				CorrectIndex:    0,
				ExplanationHTML: `<p>Salam pagi</p><script>xss()</script>`,
			},
		},
	}
	draft, err := disabledSvc.CreateSet(context.Background(), adminID, draftIn)
	if err != nil {
		t.Fatalf("draft save without credentials should succeed, got %v", err)
	}
	if strings.Contains(draft.Items[0].ExplanationHTML, "<script>") {
		t.Fatalf("explanation_html not sanitized: %q", draft.Items[0].ExplanationHTML)
	}

	// Trying to publish draft without credentials returns 503
	pubIn := draftIn
	pubIn.IsPublished = true
	pubIn.Version = draft.Version
	itemID := draft.Items[0].ID
	pubIn.Items[0].ID = &itemID
	if _, err := disabledSvc.UpdateSet(context.Background(), adminID, draft.ID, pubIn); !errors.Is(err, ErrServiceUnavailable) {
		t.Fatalf("expected ErrServiceUnavailable publishing without TTS/storage, got %v", err)
	}

	// 2. With mocked TTS + storage, RenderSetAudio renders 1 item + 2 sokuji option audios = 3 renders
	tts := &mockTTS{enabled: true}
	st := &mockStorage{enabled: true}
	svc := NewService(nil, repo, nil, nil, tts, st, "choukai-audio", "choukai-images")

	r1, err := svc.RenderSetAudio(context.Background(), adminID, draft.ID)
	if err != nil || r1.RenderedCount != 3 || r1.SkippedCount != 0 || len(tts.calls) != 3 {
		t.Fatalf("first RenderSetAudio mismatch: res=%+v calls=%d err=%v", r1, len(tts.calls), err)
	}

	// Second RenderSetAudio with unchanged scripts skips ALL 3 (0 TTS calls!)
	r2, err := svc.RenderSetAudio(context.Background(), adminID, draft.ID)
	if err != nil || r2.RenderedCount != 0 || r2.SkippedCount != 3 || len(tts.calls) != 3 {
		t.Fatalf("second RenderSetAudio must skip unchanged hashes: res=%+v calls=%d err=%v", r2, len(tts.calls), err)
	}

	// Publishing now skips re-render because hashes already match!
	pub, err := svc.UpdateSet(context.Background(), adminID, draft.ID, pubIn)
	if err != nil || !pub.IsPublished || len(tts.calls) != 3 {
		t.Fatalf("publish after render should not re-render: pub=%+v calls=%d err=%v", pub, len(tts.calls), err)
	}
}

func TestListeningPracticeVsSimulationAttemptsAndXP(t *testing.T) {
	repo := newMockListeningRepo()
	act := newMockActivityRecorder()
	tts := &mockTTS{enabled: true}
	st := &mockStorage{enabled: true}
	adminID := uuid.New()
	studentID := uuid.New()
	svc := NewService(nil, repo, act, nil, tts, st, "choukai-audio", "choukai-images")

	created, err := svc.CreateSet(context.Background(), adminID, SetInput{
		Title:       "Kadai N5",
		Level:       "N5",
		ItemType:    ItemTypeKadai,
		OrderIndex:  1,
		IsPublished: true,
		Items: []ItemInput{
			{
				PromptText:      "Soal 1",
				Script:          []ScriptTurn{{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "テスト1"}},
				Options:         []OptionInput{{Label: "A"}, {Label: "B"}},
				CorrectIndex:    1,
				ExplanationHTML: "<p>Jawabannya B</p>",
			},
			{
				PromptText:      "Soal 2",
				Script:          []ScriptTurn{{Speaker: "A", Voice: "ja-JP-KeitaNeural", Text: "テスト2"}},
				Options:         []OptionInput{{Label: "A"}, {Label: "B"}},
				CorrectIndex:    0,
				ExplanationHTML: "<p>Jawabannya A</p>",
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateSet() error = %v", err)
	}

	// 1. Practice attempt allows per-item answer reveal and merges on submit
	pStart, err := svc.StartAttempt(context.Background(), studentID, created.ID, StartAttemptRequest{Mode: AttemptModePractice})
	if err != nil || len(pStart.Items) != 2 || pStart.Items[0].AudioURL == "" {
		t.Fatalf("StartAttempt(practice) failed: %+v err=%v", pStart, err)
	}
	ans1, err := svc.AnswerPracticeItem(context.Background(), studentID, pStart.AttemptID, AnswerItemRequest{
		ItemID:        created.Items[0].ID,
		SelectedIndex: 1,
	})
	if err != nil || !ans1.IsCorrect || ans1.CorrectIndex != 1 || len(ans1.Script) != 1 {
		t.Fatalf("AnswerPracticeItem failed: %+v err=%v", ans1, err)
	}

	// In-progress GET hides review_items
	inProg, err := svc.GetAttemptDetail(context.Background(), studentID, pStart.AttemptID)
	if err != nil || inProg.SubmittedAt != nil || len(inProg.ReviewItems) != 0 || len(inProg.Items) != 2 {
		t.Fatalf("in-progress GetAttemptDetail must hide review: %+v err=%v", inProg, err)
	}

	// Submit remaining item -> merges item 0 (correct) + item 1 (wrong) = 50%, awards 2 XP
	sub1, err := svc.SubmitAttempt(context.Background(), studentID, pStart.AttemptID, SubmitAttemptRequest{
		Answers: []AnswerItemRequest{{ItemID: created.Items[1].ID, SelectedIndex: 1}},
	})
	if err != nil || sub1.CorrectCount != 1 || sub1.ScorePercent != 50 || sub1.XPAwarded != 2 || len(sub1.Items) != 2 {
		t.Fatalf("SubmitAttempt(practice) failed: %+v err=%v", sub1, err)
	}

	// Re-submitting same attempt returns ErrAttemptAlreadySubmitted
	if _, err := svc.SubmitAttempt(context.Background(), studentID, pStart.AttemptID, SubmitAttemptRequest{}); !errors.Is(err, ErrAttemptAlreadySubmitted) {
		t.Fatalf("expected ErrAttemptAlreadySubmitted, got %v", err)
	}

	// 2. Simulation attempt rejects AnswerPracticeItem with ErrPracticeModeOnly; submit same day awards 0 extra XP
	sStart, err := svc.StartAttempt(context.Background(), studentID, created.ID, StartAttemptRequest{Mode: AttemptModeSimulation})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AnswerPracticeItem(context.Background(), studentID, sStart.AttemptID, AnswerItemRequest{
		ItemID:        created.Items[0].ID,
		SelectedIndex: 1,
	}); !errors.Is(err, ErrPracticeModeOnly) {
		t.Fatalf("expected ErrPracticeModeOnly in simulation mode, got %v", err)
	}
	sub2, err := svc.SubmitAttempt(context.Background(), studentID, sStart.AttemptID, SubmitAttemptRequest{
		Answers: []AnswerItemRequest{
			{ItemID: created.Items[0].ID, SelectedIndex: 1},
			{ItemID: created.Items[1].ID, SelectedIndex: 0},
		},
	})
	if err != nil || sub2.ScorePercent != 100 || sub2.XPAwarded != 0 {
		t.Fatalf("second attempt same day must score 100 and award 0 extra XP: %+v err=%v", sub2, err)
	}
}

func TestValidateImageMediaPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	data, mimeType, ext, err := ValidateImageMedia("situation.png", "image/png", bytes.NewReader(buf.Bytes()))
	if err != nil || len(data) == 0 || mimeType != "image/png" || ext != ".png" {
		t.Fatalf("ValidateImageMedia PNG failed: mime=%q ext=%q err=%v", mimeType, ext, err)
	}
	if _, _, _, err := ValidateImageMedia("bad.png", "image/png", strings.NewReader("not-an-image")); err == nil {
		t.Fatal("expected invalid image error")
	}
}

func TestUpdateSetRejectsForeignItemID(t *testing.T) {
	repo := newMockListeningRepo()
	adminID := uuid.New()
	svc := NewService(nil, repo, nil, nil, nil, nil, "choukai-audio", "choukai-images")

	setA, err := svc.CreateSet(context.Background(), adminID, SetInput{
		Title:      "Set A",
		Level:      "N5",
		ItemType:   ItemTypeKadai,
		OrderIndex: 1,
		Items: []ItemInput{{
			PromptText:   "Prompt A",
			Script:       []ScriptTurn{{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "テストA"}},
			Options:      []OptionInput{{Label: "1"}, {Label: "2"}},
			CorrectIndex: 0,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	setB, err := svc.CreateSet(context.Background(), adminID, SetInput{
		Title:      "Set B",
		Level:      "N5",
		ItemType:   ItemTypeKadai,
		OrderIndex: 2,
		Items: []ItemInput{{
			PromptText:   "Prompt B",
			Script:       []ScriptTurn{{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "テストB"}},
			Options:      []OptionInput{{Label: "1"}, {Label: "2"}},
			CorrectIndex: 0,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	foreignID := setB.Items[0].ID
	_, err = svc.UpdateSet(context.Background(), adminID, setA.ID, SetInput{
		Title:      "Set A Edited",
		Level:      "N5",
		ItemType:   ItemTypeKadai,
		OrderIndex: 1,
		Version:    setA.Version,
		Items: []ItemInput{{
			ID:           &foreignID,
			PromptText:   "Hijacked",
			Script:       []ScriptTurn{{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "テストA"}},
			Options:      []OptionInput{{Label: "1"}, {Label: "2"}},
			CorrectIndex: 0,
		}},
	})
	var fe FieldErrors
	if !errors.As(err, &fe) || fe["items.0.id"] == "" {
		t.Fatalf("expected FieldErrors[items.0.id], got %v", err)
	}
}

type stubListeningLevelAccess func(ctx context.Context, userID, levelID uuid.UUID) (bool, error)

func (f stubListeningLevelAccess) CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error) {
	return f(ctx, userID, levelID)
}

func TestListeningLevelAccessGatingAcrossListOverviewAndAttempts(t *testing.T) {
	repo := newMockListeningRepo()
	n5ID := repo.levelByCode["N5"]
	n4ID := uuid.MustParse("11111111-1111-1111-1111-111111111114")
	repo.levelByCode["N4"] = n4ID

	adminID := uuid.New()
	studentID := uuid.New()
	tts := &mockTTS{enabled: true}
	st := &mockStorage{enabled: true}

	allowAllSvc := NewService(nil, repo, nil, AllowAllLevelAccess{}, tts, st, "choukai-audio", "choukai-images")
	n5Set, err := allowAllSvc.CreateSet(context.Background(), adminID, SetInput{
		Title: "N5 Set", Level: "N5", ItemType: ItemTypeKadai, OrderIndex: 1, IsPublished: true,
		Items: []ItemInput{{
			PromptText: "Q1", Script: []ScriptTurn{{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "はい"}},
			Options: []OptionInput{{Label: "1"}, {Label: "2"}}, CorrectIndex: 0,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	n4Set, err := allowAllSvc.CreateSet(context.Background(), adminID, SetInput{
		Title: "N4 Set", Level: "N4", ItemType: ItemTypeKadai, OrderIndex: 1, IsPublished: true,
		Items: []ItemInput{{
			PromptText: "Q1", Script: []ScriptTurn{{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "いいえ"}},
			Options: []OptionInput{{Label: "1"}, {Label: "2"}}, CorrectIndex: 0,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Start an attempt on N4 while active, then lock N4
	att, err := allowAllSvc.StartAttempt(context.Background(), studentID, n4Set.ID, StartAttemptRequest{Mode: AttemptModePractice})
	if err != nil {
		t.Fatal(err)
	}

	onlyN5 := stubListeningLevelAccess(func(_ context.Context, _, levelID uuid.UUID) (bool, error) {
		return levelID == n5ID, nil
	})
	gatedSvc := NewService(nil, repo, nil, onlyN5, tts, st, "choukai-audio", "choukai-images")

	// ListStudentSets excludes N4
	sets, meta, err := gatedSvc.ListStudentSets(context.Background(), studentID, SetFilter{})
	if err != nil || len(sets) != 1 || meta.Total != 1 || sets[0].ID != n5Set.ID {
		t.Fatalf("expected only N5 set, got len=%d meta=%+v sets=%+v err=%v", len(sets), meta, sets, err)
	}

	// Overview, StartAttempt, GetAttemptDetail, AnswerPracticeItem, SubmitAttempt all return ErrLevelAccessRequired for N4
	if _, err := gatedSvc.GetStudentSetOverview(context.Background(), studentID, n4Set.ID); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("GetStudentSetOverview expected ErrLevelAccessRequired, got %v", err)
	}
	if _, err := gatedSvc.StartAttempt(context.Background(), studentID, n4Set.ID, StartAttemptRequest{Mode: AttemptModePractice}); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("StartAttempt expected ErrLevelAccessRequired, got %v", err)
	}
	if _, err := gatedSvc.GetAttemptDetail(context.Background(), studentID, att.AttemptID); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("GetAttemptDetail expected ErrLevelAccessRequired, got %v", err)
	}
	if _, err := gatedSvc.AnswerPracticeItem(context.Background(), studentID, att.AttemptID, AnswerItemRequest{ItemID: n4Set.Items[0].ID, SelectedIndex: 0}); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("AnswerPracticeItem expected ErrLevelAccessRequired, got %v", err)
	}
	if _, err := gatedSvc.SubmitAttempt(context.Background(), studentID, att.AttemptID, SubmitAttemptRequest{}); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("SubmitAttempt expected ErrLevelAccessRequired, got %v", err)
	}
}
