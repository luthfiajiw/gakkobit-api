package srs

import (
	"context"
	"encoding/json"
	"errors"
	"nihon-no-hikari-api/internal/learningaccess"
	"time"

	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/kanastroke"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	UseTx(tx pgx.Tx) Repository
	GetUserConfig(ctx context.Context, userID uuid.UUID) (UserSRSConfig, error)
	GetTopicInfo(ctx context.Context, topicID uuid.UUID) (TopicInfo, error)
	EnrollTopic(ctx context.Context, userID, topicID uuid.UUID) error
	EnrollKanjiSet(ctx context.Context, userID, setID uuid.UUID, kanjiIDs []uuid.UUID) error
	GetKanjiSetStatus(ctx context.Context, userID, setID uuid.UUID, dayEndUTC time.Time) (EnrollmentStatus, error)
	EnrollGrammarTopic(ctx context.Context, userID, topicID uuid.UUID, pointIDs []uuid.UUID) error
	GetGrammarTopicStatus(ctx context.Context, userID, topicID uuid.UUID, dayEndUTC time.Time) (EnrollmentStatus, error)
	ResetTopic(ctx context.Context, userID, topicID uuid.UUID) error
	GetTopicStatus(ctx context.Context, userID, topicID uuid.UUID, dayEndUTC time.Time) (TopicEnrollmentStatus, error)
	GetSummary(ctx context.Context, userID uuid.UUID, dayStartUTC, dayEndUTC time.Time, dailyNewLimit int) (Summary, error)
	GetSessionCards(ctx context.Context, userID uuid.UUID, dayEndUTC time.Time, dueLimit, newLimit int) ([]SessionCardRow, error)
	FindReviewLogByIdempotency(ctx context.Context, userID uuid.UUID, idempotencyKey string) (*ReviewLog, error)
	LockCardForReview(ctx context.Context, userID uuid.UUID, itemType ItemType, itemID uuid.UUID) (LockedCard, error)
	UpdateCardAndInsertLog(ctx context.Context, userID uuid.UUID, itemType ItemType, itemID uuid.UUID, next CardState, introducedAt time.Time, log ReviewLog) error
	GetMasteryByLevel(ctx context.Context, userID uuid.UUID) ([]LevelMastery, error)
	GetAccuracySince(ctx context.Context, userID uuid.UUID, since time.Time) (totalReviews int, correctReviews int, err error)
}

type dbRepository struct {
	q db.Querier
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &dbRepository{q: pool}
}

func (r *dbRepository) UseTx(tx pgx.Tx) Repository {
	return &dbRepository{q: tx}
}

func (r *dbRepository) GetUserConfig(ctx context.Context, userID uuid.UUID) (UserSRSConfig, error) {
	var cfg UserSRSConfig
	var dailyNewLimit int16
	err := r.q.QueryRow(ctx, `
		SELECT timezone, daily_new_limit
		FROM users
		WHERE id = $1
	`, userID).Scan(&cfg.Timezone, &dailyNewLimit)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return UserSRSConfig{}, utils.ErrUserNotFound
		}
		return UserSRSConfig{}, err
	}
	cfg.DailyNewLimit = int(dailyNewLimit)
	return cfg, nil
}

func (r *dbRepository) GetTopicInfo(ctx context.Context, topicID uuid.UUID) (TopicInfo, error) {
	var info TopicInfo
	err := r.q.QueryRow(ctx, `
		SELECT t.id, t.level_id, t.is_active, t.is_visible
		FROM kotoba_topics t
		JOIN levels l ON l.id = t.level_id
		WHERE t.id = $1 AND l.is_active = true
	`, topicID).Scan(&info.ID, &info.LevelID, &info.IsActive, &info.IsVisible)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return TopicInfo{}, ErrTopicNotFound
		}
		return TopicInfo{}, err
	}
	return info, nil
}

func (r *dbRepository) EnrollTopic(ctx context.Context, userID, topicID uuid.UUID) error {
	if p := learningaccess.From(ctx); p != nil && p.Count(topicID) == 0 {
		return ErrLevelAccessRequired
	}
	if _, err := r.q.Exec(ctx, `
		INSERT INTO srs_enrollments (user_id, source_type, source_id)
		VALUES ($1, 'kotoba_topic', $2)
		ON CONFLICT (user_id, source_type, source_id) DO NOTHING
	`, userID, topicID); err != nil {
		return err
	}

	_, err := r.q.Exec(ctx, `
		INSERT INTO srs_cards (user_id, item_type, item_id, source_type, source_id)
		SELECT $1, 'vocabulary', v.id, 'kotoba_topic', $2
		FROM kotoba_vocabularies v
		WHERE v.topic_id = $2
		  AND ($3::uuid[] IS NULL OR v.id=ANY($3::uuid[]))
		ON CONFLICT (user_id, item_type, item_id) DO NOTHING
	`, userID, topicID, learningaccess.From(ctx).IDs("vocabulary"))
	return err
}

func (r *dbRepository) EnrollKanjiSet(ctx context.Context, userID, setID uuid.UUID, kanjiIDs []uuid.UUID) error {
	kanjiIDs = learningaccess.Filter(ctx, kanjiIDs, "kanji", func(id uuid.UUID) uuid.UUID { return id })
	if len(kanjiIDs) == 0 && learningaccess.From(ctx) != nil {
		return ErrLevelAccessRequired
	}
	if _, err := r.q.Exec(ctx, `
		INSERT INTO srs_enrollments (user_id, source_type, source_id)
		VALUES ($1, 'kanji_set', $2)
		ON CONFLICT (user_id, source_type, source_id) DO NOTHING
	`, userID, setID); err != nil {
		return err
	}

	if len(kanjiIDs) == 0 {
		return nil
	}

	idStrings := make([]string, len(kanjiIDs))
	for i, id := range kanjiIDs {
		idStrings[i] = id.String()
	}

	_, err := r.q.Exec(ctx, `
		INSERT INTO srs_cards (user_id, item_type, item_id, source_type, source_id)
		SELECT $1, 'kanji', k.id, 'kanji_set', $2
		FROM kanji k
		JOIN levels l ON l.id = k.level_id
		WHERE k.id = ANY($3::uuid[])
		  AND k.is_published = true
		  AND l.is_active = true
		ON CONFLICT (user_id, item_type, item_id) DO NOTHING
	`, userID, setID, idStrings)
	return err
}

func (r *dbRepository) GetKanjiSetStatus(ctx context.Context, userID, setID uuid.UUID, dayEndUTC time.Time) (EnrollmentStatus, error) {
	status := EnrollmentStatus{
		SourceType: SourceTypeKanjiSet,
		SourceID:   setID,
	}

	var enrolledAt *time.Time
	err := r.q.QueryRow(ctx, `
		SELECT enrolled_at
		FROM srs_enrollments
		WHERE user_id = $1 AND source_type = 'kanji_set' AND source_id = $2
	`, userID, setID).Scan(&enrolledAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return EnrollmentStatus{}, err
	}
	if err == nil {
		status.Enrolled = true
		status.EnrolledAt = enrolledAt
	}

	err = r.q.QueryRow(ctx, `
		SELECT
			COUNT(*)::int AS total_cards,
			COUNT(*) FILTER (WHERE c.introduced_at IS NULL)::int AS new_cards,
			COUNT(*) FILTER (WHERE c.introduced_at IS NOT NULL AND c.state IN (1, 3))::int AS learning_cards,
			COUNT(*) FILTER (WHERE c.state = 2 AND c.stability < $4)::int AS review_cards,
			COUNT(*) FILTER (WHERE c.state = 2 AND c.stability >= $4)::int AS mastered_cards,
			COUNT(*) FILTER (WHERE k.is_published AND kl.is_active AND c.introduced_at IS NOT NULL AND c.due_at < $3)::int AS due_cards
		FROM srs_cards c
		JOIN kanji k ON k.id = c.item_id
		JOIN levels kl ON kl.id = k.level_id
		WHERE c.user_id = $1
		  AND c.item_type = 'kanji'
		  AND c.source_type = 'kanji_set'
		  AND c.source_id = $2
		  AND ($5::uuid[] IS NULL OR c.item_id=ANY($5::uuid[]))
	`, userID, setID, dayEndUTC, MasteryStabilityDays, learningaccess.From(ctx).IDs("kanji")).Scan(
		&status.TotalCards,
		&status.NewCards,
		&status.LearningCards,
		&status.ReviewCards,
		&status.MasteredCards,
		&status.DueCards,
	)
	if err != nil {
		return EnrollmentStatus{}, err
	}

	return status, nil
}

func (r *dbRepository) EnrollGrammarTopic(ctx context.Context, userID, topicID uuid.UUID, pointIDs []uuid.UUID) error {
	pointIDs = learningaccess.Filter(ctx, pointIDs, "grammar", func(id uuid.UUID) uuid.UUID { return id })
	if len(pointIDs) == 0 && learningaccess.From(ctx) != nil {
		return ErrLevelAccessRequired
	}
	if _, err := r.q.Exec(ctx, `
		INSERT INTO srs_enrollments (user_id, source_type, source_id)
		VALUES ($1, 'grammar_topic', $2)
		ON CONFLICT (user_id, source_type, source_id) DO NOTHING
	`, userID, topicID); err != nil {
		return err
	}

	if len(pointIDs) == 0 {
		return nil
	}

	idStrings := make([]string, len(pointIDs))
	for i, id := range pointIDs {
		idStrings[i] = id.String()
	}

	_, err := r.q.Exec(ctx, `
		INSERT INTO srs_cards (user_id, item_type, item_id, source_type, source_id)
		SELECT $1, 'grammar', gp.id, 'grammar_topic', $2
		FROM grammar_points gp
		JOIN grammar_topics gt ON gt.id = gp.topic_id
		JOIN levels l ON l.id = gp.level_id
		WHERE gp.id = ANY($3::uuid[])
		  AND gp.topic_id = $2
		  AND gp.is_published = true
		  AND gt.is_published = true
		  AND l.is_active = true
		ON CONFLICT (user_id, item_type, item_id) DO NOTHING
	`, userID, topicID, idStrings)
	return err
}

func (r *dbRepository) GetGrammarTopicStatus(ctx context.Context, userID, topicID uuid.UUID, dayEndUTC time.Time) (EnrollmentStatus, error) {
	status := EnrollmentStatus{
		SourceType: SourceTypeGrammarTopic,
		SourceID:   topicID,
	}

	var enrolledAt *time.Time
	err := r.q.QueryRow(ctx, `
		SELECT enrolled_at
		FROM srs_enrollments
		WHERE user_id = $1 AND source_type = 'grammar_topic' AND source_id = $2
	`, userID, topicID).Scan(&enrolledAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return EnrollmentStatus{}, err
	}
	if err == nil {
		status.Enrolled = true
		status.EnrolledAt = enrolledAt
	}

	err = r.q.QueryRow(ctx, `
		SELECT
			COUNT(*)::int AS total_cards,
			COUNT(*) FILTER (WHERE c.introduced_at IS NULL)::int AS new_cards,
			COUNT(*) FILTER (WHERE c.introduced_at IS NOT NULL AND c.state IN (1, 3))::int AS learning_cards,
			COUNT(*) FILTER (WHERE c.state = 2 AND c.stability < $4)::int AS review_cards,
			COUNT(*) FILTER (WHERE c.state = 2 AND c.stability >= $4)::int AS mastered_cards,
			COUNT(*) FILTER (WHERE gp.is_published AND gt.is_published AND gl.is_active AND c.introduced_at IS NOT NULL AND c.due_at < $3)::int AS due_cards
		FROM srs_cards c
		JOIN grammar_points gp ON gp.id = c.item_id
		JOIN grammar_topics gt ON gt.id = gp.topic_id
		JOIN levels gl ON gl.id = gp.level_id
		WHERE c.user_id = $1
		  AND c.item_type = 'grammar'
		  AND c.source_type = 'grammar_topic'
		  AND c.source_id = $2
		  AND ($5::uuid[] IS NULL OR c.item_id=ANY($5::uuid[]))
	`, userID, topicID, dayEndUTC, MasteryStabilityDays, learningaccess.From(ctx).IDs("grammar")).Scan(
		&status.TotalCards,
		&status.NewCards,
		&status.LearningCards,
		&status.ReviewCards,
		&status.MasteredCards,
		&status.DueCards,
	)
	if err != nil {
		return EnrollmentStatus{}, err
	}

	return status, nil
}

func (r *dbRepository) ResetTopic(ctx context.Context, userID, topicID uuid.UUID) error {
	if _, err := r.q.Exec(ctx, `
		DELETE FROM srs_cards
		WHERE user_id = $1 AND source_type = 'kotoba_topic' AND source_id = $2
	`, userID, topicID); err != nil {
		return err
	}
	_, err := r.q.Exec(ctx, `
		DELETE FROM srs_enrollments
		WHERE user_id = $1 AND source_type = 'kotoba_topic' AND source_id = $2
	`, userID, topicID)
	return err
}

func (r *dbRepository) GetTopicStatus(ctx context.Context, userID, topicID uuid.UUID, dayEndUTC time.Time) (TopicEnrollmentStatus, error) {
	status := TopicEnrollmentStatus{TopicID: topicID}

	var enrolledAt *time.Time
	err := r.q.QueryRow(ctx, `
		SELECT enrolled_at
		FROM srs_enrollments
		WHERE user_id = $1 AND source_type = 'kotoba_topic' AND source_id = $2
	`, userID, topicID).Scan(&enrolledAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return TopicEnrollmentStatus{}, err
	}
	if err == nil {
		status.Enrolled = true
		status.EnrolledAt = enrolledAt
	}

	err = r.q.QueryRow(ctx, `
		SELECT
			COUNT(*)::int AS total_cards,
			COUNT(*) FILTER (WHERE c.introduced_at IS NULL)::int AS new_cards,
			COUNT(*) FILTER (WHERE c.introduced_at IS NOT NULL AND c.state IN (1, 3))::int AS learning_cards,
			COUNT(*) FILTER (WHERE c.state = 2 AND c.stability < $4)::int AS review_cards,
			COUNT(*) FILTER (WHERE c.state = 2 AND c.stability >= $4)::int AS mastered_cards,
			COUNT(*) FILTER (WHERE t.is_active AND t.is_visible AND l.is_active AND c.introduced_at IS NOT NULL AND c.due_at < $3)::int AS due_cards
		FROM srs_cards c
		JOIN kotoba_topics t ON t.id = c.source_id
		JOIN levels l ON l.id = t.level_id
		WHERE c.user_id = $1
		  AND c.item_type = 'vocabulary'
		  AND c.source_type = 'kotoba_topic'
		  AND c.source_id = $2
		  AND ($5::uuid[] IS NULL OR c.item_id=ANY($5::uuid[]))
	`, userID, topicID, dayEndUTC, MasteryStabilityDays, learningaccess.From(ctx).IDs("vocabulary")).Scan(
		&status.TotalCards,
		&status.NewCards,
		&status.LearningCards,
		&status.ReviewCards,
		&status.MasteredCards,
		&status.DueCards,
	)
	if err != nil {
		return TopicEnrollmentStatus{}, err
	}

	return status, nil
}

func accessibleCards(ctx context.Context) string {
	if learningaccess.From(ctx) == nil {
		return ""
	}
	return ` AND (c.item_type::text,c.item_id) IN (SELECT source_type,source_id FROM learning_grants($1) WHERE item_key='') `
}

func (r *dbRepository) GetSummary(ctx context.Context, userID uuid.UUID, dayStartUTC, dayEndUTC time.Time, dailyNewLimit int) (Summary, error) {
	var dueCount, unintroducedCount, newIntroducedToday, enrolledTopicsCount, totalCards int

	err := r.q.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE (
				(c.item_type = 'vocabulary' AND t.is_active AND t.is_visible AND COALESCE(vl.is_active, false))
				OR (c.item_type = 'kanji' AND k.is_published AND COALESCE(kl.is_active, false))
				OR (c.item_type = 'grammar' AND gp.is_published AND gt.is_published AND COALESCE(gl.is_active, false))
			) AND c.introduced_at IS NOT NULL AND c.due_at < $3)::int AS due_count,
			COUNT(*) FILTER (WHERE (
				(c.item_type = 'vocabulary' AND t.is_active AND t.is_visible AND COALESCE(vl.is_active, false))
				OR (c.item_type = 'kanji' AND k.is_published AND COALESCE(kl.is_active, false))
				OR (c.item_type = 'grammar' AND gp.is_published AND gt.is_published AND COALESCE(gl.is_active, false))
			) AND c.introduced_at IS NULL)::int AS unintroduced_count,
			(SELECT count(*)::int FROM srs_cards introduced WHERE introduced.user_id=$1
				AND introduced.introduced_at >= $2 AND introduced.introduced_at < $3) AS new_introduced_today,
			COUNT(*) FILTER (WHERE (
				(c.item_type = 'vocabulary' AND t.is_active AND t.is_visible AND COALESCE(vl.is_active, false))
				OR (c.item_type = 'kanji' AND k.is_published AND COALESCE(kl.is_active, false))
				OR (c.item_type = 'grammar' AND gp.is_published AND gt.is_published AND COALESCE(gl.is_active, false))
			))::int AS total_cards
		FROM srs_cards c
		LEFT JOIN kotoba_topics t ON c.source_type = 'kotoba_topic' AND t.id = c.source_id
		LEFT JOIN levels vl ON vl.id = t.level_id
		LEFT JOIN kanji k ON c.item_type = 'kanji' AND k.id = c.item_id
		LEFT JOIN levels kl ON kl.id = k.level_id
		LEFT JOIN grammar_points gp ON c.item_type = 'grammar' AND gp.id = c.item_id
		LEFT JOIN grammar_topics gt ON gt.id = gp.topic_id
		LEFT JOIN levels gl ON gl.id = gp.level_id
		WHERE c.user_id = $1
	`+accessibleCards(ctx), userID, dayStartUTC, dayEndUTC).Scan(&dueCount, &unintroducedCount, &newIntroducedToday, &totalCards)
	if err != nil {
		return Summary{}, err
	}

	err = r.q.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM srs_enrollments e
		LEFT JOIN kotoba_topics t ON e.source_type = 'kotoba_topic' AND t.id = e.source_id
		LEFT JOIN levels vl ON vl.id = t.level_id
		LEFT JOIN grammar_topics gt ON e.source_type = 'grammar_topic' AND gt.id = e.source_id
		LEFT JOIN levels gl ON gl.id = gt.level_id
		WHERE e.user_id = $1
		  AND (
			(e.source_type = 'kotoba_topic' AND t.is_active AND t.is_visible AND COALESCE(vl.is_active, false))
			OR (e.source_type = 'kanji_set' AND EXISTS (
				SELECT 1
				FROM srs_cards sc
				JOIN kanji k ON k.id = sc.item_id
				JOIN levels kl ON kl.id = k.level_id
				WHERE sc.user_id = e.user_id
				  AND sc.source_type = 'kanji_set'
				  AND sc.source_id = e.source_id
				  AND k.is_published
				  AND kl.is_active
			))
			OR (e.source_type = 'grammar_topic' AND gt.is_published AND COALESCE(gl.is_active, false))
		  )
	`, userID).Scan(&enrolledTopicsCount)
	if err != nil {
		return Summary{}, err
	}

	remainingQuota := max(dailyNewLimit-newIntroducedToday, 0)
	newAvailable := min(unintroducedCount, remainingQuota)

	return Summary{
		DueCount:            dueCount,
		NewAvailableCount:   newAvailable,
		NewIntroducedToday:  newIntroducedToday,
		DailyNewLimit:       dailyNewLimit,
		EnrolledTopicsCount: enrolledTopicsCount,
		TotalCards:          totalCards,
	}, nil
}

const sessionCardSelect = `
	SELECT
		c.item_type::text,
		c.item_id,
		c.source_type::text,
		c.source_id,
		COALESCE(t.title, gt.title, ''),
		COALESCE(vl.code, kl.code, gl.code, ''),
		c.introduced_at,
		c.state,
		c.stability,
		c.difficulty,
		c.elapsed_days,
		c.scheduled_days,
		c.reps,
		c.lapses,
		c.due_at,
		c.last_review_at,
		COALESCE(v.kanji, ''),
		COALESCE(v.hiragana, ''),
		v.furigana,
		COALESCE(v.romaji, ''),
		COALESCE(v.translation, ''),
		COALESCE(v.example_japanese, ''),
		COALESCE(v.example_indonesian, ''),
		COALESCE(v.type::text, ''),
		k.level_id,
		COALESCE(k.character, ''),
		k.meanings_id,
		k.onyomi,
		k.kunyomi,
		COALESCE(k.stroke_count, 0),
		kr.id,
		kr.character,
		kr.name_id,
		kr.stroke_count,
		k.stroke_data,
		COALESCE(gp.pattern, ''),
		COALESCE(gp.meaning_short, ''),
		gp.formula
	FROM srs_cards c
	LEFT JOIN kotoba_topics t ON c.source_type = 'kotoba_topic' AND t.id = c.source_id
	LEFT JOIN levels vl ON vl.id = t.level_id
	LEFT JOIN kotoba_vocabularies v ON c.item_type = 'vocabulary' AND v.id = c.item_id
	LEFT JOIN kanji k ON c.item_type = 'kanji' AND k.id = c.item_id
	LEFT JOIN levels kl ON kl.id = k.level_id
	LEFT JOIN kanji_radicals kr ON kr.id = k.radical_id
	LEFT JOIN grammar_points gp ON c.item_type = 'grammar' AND gp.id = c.item_id
	LEFT JOIN grammar_topics gt ON gt.id = gp.topic_id
	LEFT JOIN levels gl ON gl.id = gp.level_id
`

func scanSessionCardRow(rows pgx.Rows) (SessionCardRow, error) {
	var row SessionCardRow
	var itemTypeRaw, sourceTypeRaw string
	var furiganaRaw, strokeRaw, formulaRaw []byte
	var kanjiChar, grammarPattern, grammarMeaning string
	var kanjiMeaningsID, kanjiOnyomi, kanjiKunyomi []string
	var kanjiStrokeCount int16
	var radID, radStrokes *int16
	var radChar, radName *string

	err := rows.Scan(
		&itemTypeRaw,
		&row.ItemID,
		&sourceTypeRaw,
		&row.SourceID,
		&row.TopicTitle,
		&row.Level,
		&row.IntroducedAt,
		&row.CardState.State,
		&row.CardState.Stability,
		&row.CardState.Difficulty,
		&row.CardState.ElapsedDays,
		&row.CardState.ScheduledDays,
		&row.CardState.Reps,
		&row.CardState.Lapses,
		&row.CardState.DueAt,
		&row.CardState.LastReviewAt,
		&row.Kanji,
		&row.Hiragana,
		&furiganaRaw,
		&row.Romaji,
		&row.Translation,
		&row.Example.Japanese,
		&row.Example.Indonesian,
		&row.Type,
		&row.KanjiLevelID,
		&kanjiChar,
		&kanjiMeaningsID,
		&kanjiOnyomi,
		&kanjiKunyomi,
		&kanjiStrokeCount,
		&radID,
		&radChar,
		&radName,
		&radStrokes,
		&strokeRaw,
		&grammarPattern,
		&grammarMeaning,
		&formulaRaw,
	)
	if err != nil {
		return SessionCardRow{}, err
	}
	row.ItemType = ItemType(itemTypeRaw)
	row.SourceType = SourceType(sourceTypeRaw)
	row.Furigana = make([]Furigana, 0)
	if len(furiganaRaw) > 0 {
		if err := json.Unmarshal(furiganaRaw, &row.Furigana); err != nil {
			return SessionCardRow{}, err
		}
	}
	switch row.ItemType {
	case ItemTypeKanji:
		if kanjiMeaningsID == nil {
			kanjiMeaningsID = make([]string, 0)
		}
		if kanjiOnyomi == nil {
			kanjiOnyomi = make([]string, 0)
		}
		if kanjiKunyomi == nil {
			kanjiKunyomi = make([]string, 0)
		}
		kc := &KanjiSessionCard{
			Character:   kanjiChar,
			MeaningsID:  kanjiMeaningsID,
			Onyomi:      kanjiOnyomi,
			Kunyomi:     kanjiKunyomi,
			StrokeCount: kanjiStrokeCount,
			Level:       row.Level,
			Examples:    make([]KanjiCardExample, 0),
		}
		if radID != nil && radChar != nil && radStrokes != nil {
			name := ""
			if radName != nil {
				name = *radName
			}
			kc.Radical = &KanjiRadicalInfo{
				ID:          *radID,
				Character:   *radChar,
				NameID:      name,
				StrokeCount: *radStrokes,
			}
		}
		if len(strokeRaw) > 0 {
			var sd kanastroke.Data
			if err := json.Unmarshal(strokeRaw, &sd); err != nil {
				return SessionCardRow{}, err
			}
			kc.StrokeData = &sd
		}
		row.KanjiCard = kc
	case ItemTypeGrammar:
		formula := make([]string, 0)
		if len(formulaRaw) > 0 {
			if err := json.Unmarshal(formulaRaw, &formula); err != nil {
				return SessionCardRow{}, err
			}
		}
		row.GrammarCard = &GrammarSessionCard{
			Pattern:         grammarPattern,
			MeaningShort:    grammarMeaning,
			Formula:         formula,
			Level:           row.Level,
			TopicTitle:      row.TopicTitle,
			ExampleFurigana: make([]Furigana, 0),
		}
	}
	return row, nil
}

func (r *dbRepository) loadKanjiCardExamples(ctx context.Context, kanjiID uuid.UUID, character string, levelID *uuid.UUID, limit int) ([]KanjiCardExample, error) {
	examples := make([]KanjiCardExample, 0, limit)

	kotobaRows, err := r.q.Query(ctx, `
		SELECT v.kanji, v.hiragana, v.furigana, v.translation
		FROM kotoba_vocabularies v
		JOIN kotoba_topics t ON t.id = v.topic_id
		JOIN levels l ON l.id = t.level_id
		WHERE t.is_active = true
		  AND t.is_visible = true
		  AND l.is_active = true
		  AND POSITION($1 IN v.kanji) > 0
		  AND ($4::uuid[] IS NULL OR v.id=ANY($4::uuid[]))
		ORDER BY
			CASE WHEN $2::uuid IS NOT NULL AND t.level_id = $2 THEN 0 ELSE 1 END ASC,
			l.order_index ASC,
			t.order_index ASC,
			v.order_index ASC,
			v.id ASC
		LIMIT $3
	`, character, levelID, limit, learningaccess.From(ctx).IDs("vocabulary"))
	if err != nil {
		return nil, err
	}
	for kotobaRows.Next() {
		var ex KanjiCardExample
		var furiganaRaw []byte
		if err := kotobaRows.Scan(&ex.Word, &ex.Reading, &furiganaRaw, &ex.MeaningID); err != nil {
			kotobaRows.Close()
			return nil, err
		}
		ex.Furigana = make([]Furigana, 0)
		if len(furiganaRaw) > 0 {
			if err := json.Unmarshal(furiganaRaw, &ex.Furigana); err != nil {
				kotobaRows.Close()
				return nil, err
			}
		}
		examples = append(examples, ex)
	}
	if err := kotobaRows.Err(); err != nil {
		kotobaRows.Close()
		return nil, err
	}
	kotobaRows.Close()

	if len(examples) >= limit {
		return examples, nil
	}

	remaining := limit - len(examples)
	manualRows, err := r.q.Query(ctx, `
		SELECT word, reading, furigana, meaning_id
		FROM kanji_examples
		WHERE kanji_id = $1
		ORDER BY order_index ASC, id ASC
		LIMIT $2
	`, kanjiID, remaining)
	if err != nil {
		return nil, err
	}
	defer manualRows.Close()

	for manualRows.Next() {
		var ex KanjiCardExample
		var furiganaRaw []byte
		if err := manualRows.Scan(&ex.Word, &ex.Reading, &furiganaRaw, &ex.MeaningID); err != nil {
			return nil, err
		}
		ex.Furigana = make([]Furigana, 0)
		if len(furiganaRaw) > 0 {
			if err := json.Unmarshal(furiganaRaw, &ex.Furigana); err != nil {
				return nil, err
			}
		}
		examples = append(examples, ex)
	}
	if err := manualRows.Err(); err != nil {
		return nil, err
	}
	return examples, nil
}

func (r *dbRepository) loadGrammarCardExample(ctx context.Context, pointID uuid.UUID, card *GrammarSessionCard) error {
	var japanese, indonesian, highlightText string
	var furiganaRaw []byte
	var highlightStart, highlightEnd *int

	err := r.q.QueryRow(ctx, `
		SELECT japanese, furigana, indonesian, highlight_text, highlight_start, highlight_end
		FROM grammar_examples
		WHERE grammar_point_id = $1
		ORDER BY order_index ASC, id ASC
		LIMIT 1
	`, pointID).Scan(&japanese, &furiganaRaw, &indonesian, &highlightText, &highlightStart, &highlightEnd)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	furigana := make([]Furigana, 0)
	if len(furiganaRaw) > 0 {
		if err := json.Unmarshal(furiganaRaw, &furigana); err != nil {
			return err
		}
	}
	card.ExampleJapanese = japanese
	card.ExampleFurigana = furigana
	card.ExampleIndonesian = indonesian
	card.ClozeSentence = BuildClozeSentence(japanese, highlightText, highlightStart, highlightEnd)
	return nil
}

func (r *dbRepository) GetSessionCards(ctx context.Context, userID uuid.UUID, dayEndUTC time.Time, dueLimit, newLimit int) ([]SessionCardRow, error) {
	result := make([]SessionCardRow, 0)

	const activeCardFilter = `
		AND (
			(c.item_type = 'vocabulary' AND t.is_active AND t.is_visible AND COALESCE(vl.is_active, false) AND v.id IS NOT NULL)
			OR (c.item_type = 'kanji' AND k.is_published AND COALESCE(kl.is_active, false) AND k.id IS NOT NULL)
			OR (c.item_type = 'grammar' AND gp.is_published AND gt.is_published AND COALESCE(gl.is_active, false) AND gp.id IS NOT NULL)
		)
	`

	if dueLimit > 0 {
		rows, err := r.q.Query(ctx, sessionCardSelect+`
			WHERE c.user_id = $1
			`+activeCardFilter+accessibleCards(ctx)+`
			  AND c.introduced_at IS NOT NULL
			  AND c.due_at < $2
			ORDER BY c.due_at ASC, c.item_type ASC, c.item_id ASC
			LIMIT $3
		`, userID, dayEndUTC, dueLimit)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			card, err := scanSessionCardRow(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			result = append(result, card)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	if newLimit > 0 {
		rows, err := r.q.Query(ctx, sessionCardSelect+`
			WHERE c.user_id = $1
			`+activeCardFilter+accessibleCards(ctx)+`
			  AND c.introduced_at IS NULL
			ORDER BY c.added_at ASC, COALESCE(t.order_index, k.order_index, gt.order_index, 0) ASC, COALESCE(v.order_index, gp.order_index, 0) ASC, c.item_type ASC, c.item_id ASC
			LIMIT $2
		`, userID, newLimit)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			card, err := scanSessionCardRow(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			result = append(result, card)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	for i := range result {
		switch {
		case result[i].ItemType == ItemTypeKanji && result[i].KanjiCard != nil:
			examples, err := r.loadKanjiCardExamples(ctx, result[i].ItemID, result[i].KanjiCard.Character, result[i].KanjiLevelID, 3)
			if err != nil {
				return nil, err
			}
			result[i].KanjiCard.Examples = examples
		case result[i].ItemType == ItemTypeGrammar && result[i].GrammarCard != nil:
			if err := r.loadGrammarCardExample(ctx, result[i].ItemID, result[i].GrammarCard); err != nil {
				return nil, err
			}
		}
	}

	return result, nil
}

func (r *dbRepository) FindReviewLogByIdempotency(ctx context.Context, userID uuid.UUID, idempotencyKey string) (*ReviewLog, error) {
	var log ReviewLog
	var itemTypeRaw string
	err := r.q.QueryRow(ctx, `
		SELECT
			l.id,
			l.user_id,
			l.item_type::text,
			l.item_id,
			l.rating,
			l.state_before,
			l.state_after,
			l.stability_after,
			l.difficulty_after,
			l.scheduled_days,
			l.duration_ms,
			l.reviewed_at,
			l.idempotency_key,
			c.due_at
		FROM srs_review_logs l
		LEFT JOIN srs_cards c
			ON c.user_id = l.user_id
		   AND c.item_type = l.item_type
		   AND c.item_id = l.item_id
		WHERE l.user_id = $1 AND l.idempotency_key = $2
	`, userID, idempotencyKey).Scan(
		&log.ID,
		&log.UserID,
		&itemTypeRaw,
		&log.ItemID,
		&log.Rating,
		&log.StateBefore,
		&log.StateAfter,
		&log.StabilityAfter,
		&log.DifficultyAfter,
		&log.ScheduledDays,
		&log.DurationMs,
		&log.ReviewedAt,
		&log.IdempotencyKey,
		&log.CurrentDueAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	log.ItemType = ItemType(itemTypeRaw)
	return &log, nil
}

func (r *dbRepository) LockCardForReview(ctx context.Context, userID uuid.UUID, itemType ItemType, itemID uuid.UUID) (LockedCard, error) {
	var card LockedCard
	var itemTypeRaw, sourceTypeRaw string
	err := r.q.QueryRow(ctx, `
		SELECT
			c.user_id,
			c.item_type::text,
			c.item_id,
			c.source_type::text,
			c.source_id,
			COALESCE(t.level_id, k.level_id, gp.level_id, '00000000-0000-0000-0000-000000000000'::uuid) AS level_id,
			CASE
				WHEN c.source_type = 'kotoba_topic' THEN COALESCE(t.is_active AND vl.is_active, false)
				WHEN c.item_type = 'kanji' THEN COALESCE(k.is_published AND kl.is_active, false)
				WHEN c.item_type = 'grammar' THEN COALESCE(gp.is_published AND gt.is_published AND gl.is_active, false)
				ELSE true
			END AS source_active,
			CASE
				WHEN c.source_type = 'kotoba_topic' THEN COALESCE(t.is_visible AND vl.is_active, false)
				WHEN c.item_type = 'kanji' THEN COALESCE(k.is_published AND kl.is_active, false)
				WHEN c.item_type = 'grammar' THEN COALESCE(gp.is_published AND gt.is_published AND gl.is_active, false)
				ELSE true
			END AS source_visible,
			c.introduced_at,
			c.state,
			c.stability,
			c.difficulty,
			c.elapsed_days,
			c.scheduled_days,
			c.reps,
			c.lapses,
			c.due_at,
			c.last_review_at
		FROM srs_cards c
		LEFT JOIN kotoba_topics t ON c.source_type = 'kotoba_topic' AND t.id = c.source_id
		LEFT JOIN levels vl ON vl.id = t.level_id
		LEFT JOIN kanji k ON c.item_type = 'kanji' AND k.id = c.item_id
		LEFT JOIN levels kl ON kl.id = k.level_id
		LEFT JOIN grammar_points gp ON c.item_type = 'grammar' AND gp.id = c.item_id
		LEFT JOIN grammar_topics gt ON gt.id = gp.topic_id
		LEFT JOIN levels gl ON gl.id = gp.level_id
		WHERE c.user_id = $1 AND c.item_type = $2::srs_item_type AND c.item_id = $3
		FOR UPDATE OF c
	`, userID, string(itemType), itemID).Scan(
		&card.UserID,
		&itemTypeRaw,
		&card.ItemID,
		&sourceTypeRaw,
		&card.SourceID,
		&card.LevelID,
		&card.SourceActive,
		&card.SourceVisible,
		&card.IntroducedAt,
		&card.CardState.State,
		&card.CardState.Stability,
		&card.CardState.Difficulty,
		&card.CardState.ElapsedDays,
		&card.CardState.ScheduledDays,
		&card.CardState.Reps,
		&card.CardState.Lapses,
		&card.CardState.DueAt,
		&card.CardState.LastReviewAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return LockedCard{}, ErrCardNotFound
		}
		return LockedCard{}, err
	}
	card.ItemType = ItemType(itemTypeRaw)
	card.SourceType = SourceType(sourceTypeRaw)
	return card, nil
}

func (r *dbRepository) UpdateCardAndInsertLog(ctx context.Context, userID uuid.UUID, itemType ItemType, itemID uuid.UUID, next CardState, introducedAt time.Time, log ReviewLog) error {
	_, err := r.q.Exec(ctx, `
		UPDATE srs_cards
		SET state = $4,
		    stability = $5,
		    difficulty = $6,
		    elapsed_days = $7,
		    scheduled_days = $8,
		    reps = $9,
		    lapses = $10,
		    due_at = $11,
		    last_review_at = $12,
		    introduced_at = COALESCE(introduced_at, $13)
		WHERE user_id = $1 AND item_type = $2::srs_item_type AND item_id = $3
	`,
		userID,
		string(itemType),
		itemID,
		next.State,
		next.Stability,
		next.Difficulty,
		next.ElapsedDays,
		next.ScheduledDays,
		next.Reps,
		next.Lapses,
		next.DueAt,
		next.LastReviewAt,
		introducedAt,
	)
	if err != nil {
		return err
	}

	_, err = r.q.Exec(ctx, `
		INSERT INTO srs_review_logs (
			id, user_id, item_type, item_id, rating, state_before, state_after,
			stability_after, difficulty_after, scheduled_days, duration_ms,
			reviewed_at, idempotency_key
		) VALUES ($1, $2, $3::srs_item_type, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`,
		log.ID,
		log.UserID,
		string(log.ItemType),
		log.ItemID,
		log.Rating,
		log.StateBefore,
		log.StateAfter,
		log.StabilityAfter,
		log.DifficultyAfter,
		log.ScheduledDays,
		log.DurationMs,
		log.ReviewedAt,
		log.IdempotencyKey,
	)
	return err
}

func (r *dbRepository) GetMasteryByLevel(ctx context.Context, userID uuid.UUID) ([]LevelMastery, error) {
	rows, err := r.q.Query(ctx, `
		WITH jlpt(code, ord) AS (
			VALUES ('N5', 1), ('N4', 2), ('N3', 3), ('N2', 4), ('N1', 5)
		)
		SELECT
			j.code AS level_code,
			COUNT(v.id)::int AS total_vocab,
			COUNT(c.item_id)::int AS enrolled_vocab,
			COUNT(c.item_id) FILTER (
				WHERE c.introduced_at IS NOT NULL AND NOT (c.state = 2 AND c.stability >= $2)
			)::int AS learning_vocab,
			COUNT(c.item_id) FILTER (
				WHERE c.state = 2 AND c.stability >= $2
			)::int AS mastered_vocab
		FROM levels l
		JOIN jlpt j ON j.code = l.code
		LEFT JOIN kotoba_topics t ON t.level_id = l.id AND t.is_active AND t.is_visible
		LEFT JOIN kotoba_vocabularies v ON v.topic_id = t.id
			AND ($3::uuid[] IS NULL OR v.id=ANY($3::uuid[]))
		LEFT JOIN srs_cards c
			ON c.item_type = 'vocabulary'
		   AND c.item_id = v.id
		   AND c.user_id = $1
		WHERE l.is_active = true
		GROUP BY j.code, j.ord
		ORDER BY j.ord ASC
	`, userID, MasteryStabilityDays, learningaccess.From(ctx).IDs("vocabulary"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]LevelMastery, 0, len(CanonicalJLPTLevels))
	for rows.Next() {
		var m LevelMastery
		if err := rows.Scan(&m.LevelCode, &m.TotalVocab, &m.EnrolledVocab, &m.LearningVocab, &m.MasteredVocab); err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *dbRepository) GetAccuracySince(ctx context.Context, userID uuid.UUID, since time.Time) (int, int, error) {
	var total, correct int
	err := r.q.QueryRow(ctx, `
		SELECT
			COUNT(*)::int AS total_reviews,
			COUNT(*) FILTER (WHERE rating > 1)::int AS correct_reviews
		FROM srs_review_logs
		WHERE user_id = $1 AND reviewed_at >= $2
	`, userID, since).Scan(&total, &correct)
	return total, correct, err
}
