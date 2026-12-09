package grammar

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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

type mockGrammarRepo struct {
	tz          string
	levelByCode map[string]uuid.UUID
	topics      map[uuid.UUID]AdminTopic
	points      map[uuid.UUID]AdminPointDetail
	examples    map[uuid.UUID][]GrammarExample
	srsStats    map[uuid.UUID]TopicSRSStats
}

func newMockGrammarRepo() *mockGrammarRepo {
	return &mockGrammarRepo{
		tz: "Asia/Jakarta",
		levelByCode: map[string]uuid.UUID{
			"N5": uuid.MustParse("11111111-1111-1111-1111-111111111115"),
			"N4": uuid.MustParse("11111111-1111-1111-1111-111111111114"),
		},
		topics:   make(map[uuid.UUID]AdminTopic),
		points:   make(map[uuid.UUID]AdminPointDetail),
		examples: make(map[uuid.UUID][]GrammarExample),
		srsStats: make(map[uuid.UUID]TopicSRSStats),
	}
}

func (m *mockGrammarRepo) UseTx(pgx.Tx) Repository { return m }

func (m *mockGrammarRepo) GetUserTimezone(context.Context, uuid.UUID) (string, error) {
	return m.tz, nil
}

func (m *mockGrammarRepo) ResolveLevelID(_ context.Context, code string, levelID *uuid.UUID) (uuid.UUID, error) {
	if code != "" {
		id, ok := m.levelByCode[code]
		if !ok {
			return uuid.Nil, FieldErrors{"level": "Level belum tersedia."}
		}
		return id, nil
	}
	if levelID != nil {
		return *levelID, nil
	}
	return uuid.Nil, FieldErrors{"level": "Level wajib diisi."}
}

func (m *mockGrammarRepo) ListStudentTopics(context.Context, TopicFilter) ([]TopicSummary, error) {
	out := make([]TopicSummary, 0)
	for _, t := range m.topics {
		if !t.IsPublished {
			continue
		}
		out = append(out, TopicSummary{
			ID:          t.ID,
			Title:       t.Title,
			Description: t.Description,
			Level:       t.Level,
			levelID:     t.LevelID,
			OrderIndex:  t.OrderIndex,
			PointCount:  t.PointCount,
		})
	}
	return out, nil
}

func (m *mockGrammarRepo) GetStudentTopic(_ context.Context, id uuid.UUID) (TopicDetail, uuid.UUID, error) {
	t, ok := m.topics[id]
	if !ok || !t.IsPublished {
		return TopicDetail{}, uuid.Nil, ErrTopicNotFound
	}
	return TopicDetail{
		TopicSummary: TopicSummary{ID: t.ID, Title: t.Title, Description: t.Description, Level: t.Level, OrderIndex: t.OrderIndex},
		Points:       make([]PointSummary, 0),
	}, t.LevelID, nil
}

func (m *mockGrammarRepo) ListTopicSRSStats(_ context.Context, _ uuid.UUID, _ []uuid.UUID, _ time.Time) (map[uuid.UUID]TopicSRSStats, error) {
	return m.srsStats, nil
}

func (m *mockGrammarRepo) ListStudentPointsPaginated(context.Context, PointFilter) ([]PointSummary, int, error) {
	return make([]PointSummary, 0), 0, nil
}

func (m *mockGrammarRepo) GetStudentPoint(_ context.Context, id uuid.UUID) (PointDetail, uuid.UUID, []uuid.UUID, error) {
	p, ok := m.points[id]
	if !ok || !p.IsPublished {
		return PointDetail{}, uuid.Nil, nil, ErrPointNotFound
	}
	t, ok := m.topics[p.TopicID]
	if !ok || !t.IsPublished {
		return PointDetail{}, uuid.Nil, nil, ErrPointNotFound
	}
	return PointDetail{
		ID:              p.ID,
		TopicID:         p.TopicID,
		TopicTitle:      t.Title,
		Level:           p.Level,
		Pattern:         p.Pattern,
		MeaningShort:    p.MeaningShort,
		Formula:         p.Formula,
		ExplanationHTML: p.ExplanationHTML,
		NotesHTML:       p.NotesHTML,
		OrderIndex:      p.OrderIndex,
	}, p.LevelID, p.RelatedPointIDs, nil
}

func (m *mockGrammarRepo) ListExamplesByPointID(_ context.Context, pointID uuid.UUID) ([]GrammarExample, error) {
	if ex, ok := m.examples[pointID]; ok {
		return ex, nil
	}
	return make([]GrammarExample, 0), nil
}

func (m *mockGrammarRepo) ListRelatedPoints(_ context.Context, ids []uuid.UUID, publishedOnly bool) ([]RelatedPointSummary, error) {
	out := make([]RelatedPointSummary, 0)
	for _, id := range ids {
		p, ok := m.points[id]
		if !ok {
			continue
		}
		if publishedOnly && (!p.IsPublished || !m.topics[p.TopicID].IsPublished) {
			continue
		}
		out = append(out, RelatedPointSummary{
			ID:           p.ID,
			TopicID:      p.TopicID,
			Level:        p.Level,
			Pattern:      p.Pattern,
			MeaningShort: p.MeaningShort,
		})
	}
	return out, nil
}

func (m *mockGrammarRepo) ResolvePublishedTopicForSRS(_ context.Context, topicID uuid.UUID) (ResolvedTopic, error) {
	t, ok := m.topics[topicID]
	if !ok || !t.IsPublished {
		return ResolvedTopic{}, ErrTopicNotFound
	}
	ids := make([]uuid.UUID, 0)
	for _, p := range m.points {
		if p.TopicID == topicID && p.IsPublished {
			ids = append(ids, p.ID)
		}
	}
	return ResolvedTopic{TopicID: t.ID, LevelID: t.LevelID, LevelCode: t.Level, PointIDs: ids}, nil
}

func (m *mockGrammarRepo) ListAdminTopicsPaginated(context.Context, TopicFilter) ([]AdminTopic, int, error) {
	out := make([]AdminTopic, 0, len(m.topics))
	for _, t := range m.topics {
		out = append(out, t)
	}
	return out, len(out), nil
}

func (m *mockGrammarRepo) GetAdminTopic(_ context.Context, id uuid.UUID) (AdminTopic, error) {
	t, ok := m.topics[id]
	if !ok {
		return AdminTopic{}, ErrTopicNotFound
	}
	return t, nil
}

func (m *mockGrammarRepo) CreateTopic(_ context.Context, id, levelID uuid.UUID, in TopicInput) error {
	m.topics[id] = AdminTopic{
		ID:          id,
		Title:       in.Title,
		Description: in.Description,
		Level:       in.Level,
		LevelID:     levelID,
		OrderIndex:  in.OrderIndex,
		IsPublished: in.IsPublished,
		Version:     1,
	}
	return nil
}

func (m *mockGrammarRepo) LockTopicVersion(_ context.Context, id uuid.UUID) (int, error) {
	t, ok := m.topics[id]
	if !ok {
		return 0, ErrTopicNotFound
	}
	return t.Version, nil
}

func (m *mockGrammarRepo) UpdateTopic(_ context.Context, id, levelID uuid.UUID, in TopicInput) error {
	t, ok := m.topics[id]
	if !ok {
		return ErrTopicNotFound
	}
	if t.Version != in.Version {
		return ErrConflict
	}
	t.Title = in.Title
	t.Description = in.Description
	t.Level = in.Level
	t.LevelID = levelID
	t.OrderIndex = in.OrderIndex
	t.IsPublished = in.IsPublished
	t.Version++
	m.topics[id] = t
	return nil
}

func (m *mockGrammarRepo) DeleteTopic(_ context.Context, id uuid.UUID) error {
	if _, ok := m.topics[id]; !ok {
		return ErrTopicNotFound
	}
	delete(m.topics, id)
	return nil
}

func (m *mockGrammarRepo) ListAdminPointsPaginated(context.Context, PointFilter) ([]AdminPointSummary, int, error) {
	return make([]AdminPointSummary, 0), 0, nil
}

func (m *mockGrammarRepo) GetAdminPoint(_ context.Context, id uuid.UUID) (AdminPointDetail, error) {
	p, ok := m.points[id]
	if !ok {
		return AdminPointDetail{}, ErrPointNotFound
	}
	return p, nil
}

func (m *mockGrammarRepo) GetTopicLevelID(_ context.Context, topicID uuid.UUID) (uuid.UUID, error) {
	t, ok := m.topics[topicID]
	if !ok {
		return uuid.Nil, FieldErrors{"topic_id": "Topik tidak ditemukan."}
	}
	return t.LevelID, nil
}

func (m *mockGrammarRepo) CountExistingPoints(_ context.Context, ids []uuid.UUID) (int, error) {
	count := 0
	for _, id := range ids {
		if _, ok := m.points[id]; ok {
			count++
		}
	}
	return count, nil
}

func (m *mockGrammarRepo) CreatePointAndExamples(_ context.Context, id, levelID uuid.UUID, in PointInput) error {
	levelCode := in.Level
	if levelCode == "" {
		levelCode = m.topics[in.TopicID].Level
	}
	m.points[id] = AdminPointDetail{
		AdminPointSummary: AdminPointSummary{
			ID:           id,
			TopicID:      in.TopicID,
			TopicTitle:   m.topics[in.TopicID].Title,
			Level:        levelCode,
			LevelID:      levelID,
			Pattern:      in.Pattern,
			MeaningShort: in.MeaningShort,
			Formula:      in.Formula,
			OrderIndex:   in.OrderIndex,
			IsPublished:  in.IsPublished,
			Version:      1,
		},
		ExplanationHTML: in.ExplanationHTML,
		NotesHTML:       in.NotesHTML,
		RelatedPointIDs: in.RelatedPointIDs,
	}
	exs := make([]GrammarExample, 0, len(in.Examples))
	for i, ex := range in.Examples {
		exs = append(exs, GrammarExample{
			ID:             uuid.New(),
			Japanese:       ex.Japanese,
			Furigana:       ex.Furigana,
			Indonesian:     ex.Indonesian,
			HighlightText:  ex.HighlightText,
			HighlightStart: ex.HighlightStart,
			HighlightEnd:   ex.HighlightEnd,
			Tokens:         ex.Tokens,
			Distractors:    ex.Distractors,
			OrderIndex:     i + 1,
		})
	}
	m.examples[id] = exs
	return nil
}

func (m *mockGrammarRepo) LockPointVersion(_ context.Context, id uuid.UUID) (int, error) {
	p, ok := m.points[id]
	if !ok {
		return 0, ErrPointNotFound
	}
	return p.Version, nil
}

func (m *mockGrammarRepo) UpdatePointAndExamples(_ context.Context, id, levelID uuid.UUID, in PointInput) error {
	p, ok := m.points[id]
	if !ok {
		return ErrPointNotFound
	}
	if p.Version != in.Version {
		return ErrConflict
	}
	p.TopicID = in.TopicID
	p.LevelID = levelID
	p.Pattern = in.Pattern
	p.MeaningShort = in.MeaningShort
	p.Formula = in.Formula
	p.ExplanationHTML = in.ExplanationHTML
	p.NotesHTML = in.NotesHTML
	p.RelatedPointIDs = in.RelatedPointIDs
	p.OrderIndex = in.OrderIndex
	p.IsPublished = in.IsPublished
	p.Version++
	m.points[id] = p

	exs := make([]GrammarExample, 0, len(in.Examples))
	for i, ex := range in.Examples {
		exs = append(exs, GrammarExample{
			ID:             uuid.New(),
			Japanese:       ex.Japanese,
			Furigana:       ex.Furigana,
			Indonesian:     ex.Indonesian,
			HighlightText:  ex.HighlightText,
			HighlightStart: ex.HighlightStart,
			HighlightEnd:   ex.HighlightEnd,
			Tokens:         ex.Tokens,
			Distractors:    ex.Distractors,
			OrderIndex:     i + 1,
		})
	}
	m.examples[id] = exs
	return nil
}

func (m *mockGrammarRepo) DeletePoint(_ context.Context, id uuid.UUID) error {
	if _, ok := m.points[id]; !ok {
		return ErrPointNotFound
	}
	delete(m.points, id)
	return nil
}

func TestGrammarPointValidationSanitizationAndRelatedCheck(t *testing.T) {
	repo := newMockGrammarRepo()
	svc := NewService(nil, repo, nil)

	topic, err := svc.CreateTopic(context.Background(), TopicInput{
		Title:       "Izin & Larangan",
		Description: "Pola izin dasar N5",
		Level:       "N5",
		OrderIndex:  1,
		IsPublished: true,
	})
	if err != nil {
		t.Fatalf("CreateTopic() error = %v", err)
	}

	start, end := 6, 10 // "ここで写真をとっ" -> let's use exact runes on "ここで食べてもいいです。"
	sentence := "ここで食べてもいいです。"
	// runes: 0:こ 1:こ 2:で 3:食 4:べ 5:て 6:も 7:い 8:い 9:で 10:す 11:。
	start, end = 5, 9 // "てもいい"

	created, err := svc.CreatePoint(context.Background(), PointInput{
		TopicID:         topic.ID,
		Pattern:         "〜てもいい",
		MeaningShort:    "Boleh melakukan ...",
		Formula:         []string{"KK bentuk て + もいい"},
		ExplanationHTML: `<p>Boleh <strong>dipakai</strong></p><script>alert(1)</script>`,
		NotesHTML:       `<p onclick="evil()">Catatan</p>`,
		OrderIndex:      1,
		IsPublished:     true,
		Examples: []ExampleInput{
			{
				Japanese:       sentence,
				Indonesian:     "Boleh makan di sini.",
				HighlightStart: &start,
				HighlightEnd:   &end,
				Tokens:         []string{"ここ", "で", "食べて", "も", "いい", "です"},
				Distractors:    []string{"は", "を"},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreatePoint() error = %v", err)
	}
	if strings.Contains(created.ExplanationHTML, "<script>") || strings.Contains(created.NotesHTML, "onclick") {
		t.Fatalf("HTML sanitizer did not strip unsafe markup: exp=%q notes=%q", created.ExplanationHTML, created.NotesHTML)
	}
	if !strings.Contains(created.ExplanationHTML, "<strong>dipakai</strong>") {
		t.Fatalf("HTML sanitizer stripped safe markup: %q", created.ExplanationHTML)
	}
	if len(created.Examples) != 1 || created.Examples[0].HighlightText != "てもいい" || len(created.Examples[0].Tokens) != 6 {
		t.Fatalf("unexpected created example: %+v", created.Examples)
	}

	// Self-referencing related_point_ids rejected
	var fe FieldErrors
	if _, err := svc.UpdatePoint(context.Background(), created.ID, PointInput{
		TopicID:         topic.ID,
		Pattern:         created.Pattern,
		MeaningShort:    created.MeaningShort,
		RelatedPointIDs: []uuid.UUID{created.ID},
		OrderIndex:      1,
		Version:         1,
	}); !errors.As(err, &fe) || fe["related_point_ids"] == "" {
		t.Fatalf("expected self-reference FieldError, got %v", err)
	}

	// Non-existent related_point_ids rejected
	if _, err := svc.UpdatePoint(context.Background(), created.ID, PointInput{
		TopicID:         topic.ID,
		Pattern:         created.Pattern,
		MeaningShort:    created.MeaningShort,
		RelatedPointIDs: []uuid.UUID{uuid.New()},
		OrderIndex:      1,
		Version:         1,
	}); !errors.As(err, &fe) || fe["related_point_ids"] == "" {
		t.Fatalf("expected missing related point FieldError, got %v", err)
	}

	// Stale version returns ErrConflict
	if _, err := svc.UpdatePoint(context.Background(), created.ID, PointInput{
		TopicID:      topic.ID,
		Pattern:      created.Pattern,
		MeaningShort: created.MeaningShort,
		OrderIndex:   1,
		Version:      99,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on stale point version, got %v", err)
	}

	// LevelAccessChecker blocks student detail when denied
	deniedSvc := NewService(nil, repo, stubLevelAccess{allow: false})
	if _, err := deniedSvc.GetStudentPoint(context.Background(), uuid.New(), created.ID); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("expected ErrLevelAccessRequired, got %v", err)
	}
	if _, err := deniedSvc.GetStudentTopic(context.Background(), uuid.New(), topic.ID); !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("expected ErrLevelAccessRequired on topic detail, got %v", err)
	}

	// ListStudentTopics excludes inactive/denied levels while keeping active ones
	n4Topic, err := svc.CreateTopic(context.Background(), TopicInput{
		Title:       "Topik N4",
		Description: "Nonaktif",
		Level:       "N4",
		OrderIndex:  2,
		IsPublished: true,
	})
	if err != nil {
		t.Fatalf("CreateTopic(N4) error = %v", err)
	}
	n5ID := repo.levelByCode["N5"]
	onlyN5 := stubLevelAccessFunc(func(_ context.Context, _, levelID uuid.UUID) (bool, error) {
		return levelID == n5ID, nil
	})
	gatedSvc := NewService(nil, repo, onlyN5)
	visibleTopics, err := gatedSvc.ListStudentTopics(context.Background(), uuid.New(), TopicFilter{})
	if err != nil {
		t.Fatalf("ListStudentTopics error = %v", err)
	}
	if len(visibleTopics) != 1 || visibleTopics[0].ID != topic.ID || visibleTopics[0].ID == n4Topic.ID {
		t.Fatalf("expected only N5 topic, got %+v", visibleTopics)
	}
}

type stubLevelAccessFunc func(ctx context.Context, userID, levelID uuid.UUID) (bool, error)

func (f stubLevelAccessFunc) CanAccessLevel(ctx context.Context, userID, levelID uuid.UUID) (bool, error) {
	return f(ctx, userID, levelID)
}
