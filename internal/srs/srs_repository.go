package srs

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"nihon-no-hikari-api/pkg/db"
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
	ResetTopic(ctx context.Context, userID, topicID uuid.UUID) error
	GetTopicStatus(ctx context.Context, userID, topicID uuid.UUID, dayEndUTC time.Time) (TopicEnrollmentStatus, error)
	GetSummary(ctx context.Context, userID uuid.UUID, dayStartUTC, dayEndUTC time.Time, dailyNewLimit int) (Summary, error)
	GetSessionCards(ctx context.Context, userID uuid.UUID, dayEndUTC time.Time, dueLimit, newLimit int) ([]SessionCardRow, error)
	FindReviewLogByIdempotency(ctx context.Context, userID uuid.UUID, idempotencyKey string) (*ReviewLog, error)
	LockCardForReview(ctx context.Context, userID, vocabularyID uuid.UUID) (LockedCard, error)
	UpdateCardAndInsertLog(ctx context.Context, userID, vocabularyID uuid.UUID, next CardState, introducedAt time.Time, log ReviewLog) error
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
		SELECT id, level_id, is_active, is_visible
		FROM kotoba_topics
		WHERE id = $1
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
	if _, err := r.q.Exec(ctx, `
		INSERT INTO srs_topic_enrollments (user_id, topic_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id, topic_id) DO NOTHING
	`, userID, topicID); err != nil {
		return err
	}

	_, err := r.q.Exec(ctx, `
		INSERT INTO srs_cards (user_id, vocabulary_id, topic_id)
		SELECT $1, v.id, $2
		FROM kotoba_vocabularies v
		WHERE v.topic_id = $2
		ON CONFLICT (user_id, vocabulary_id) DO NOTHING
	`, userID, topicID)
	return err
}

func (r *dbRepository) ResetTopic(ctx context.Context, userID, topicID uuid.UUID) error {
	if _, err := r.q.Exec(ctx, `
		DELETE FROM srs_cards
		WHERE user_id = $1 AND topic_id = $2
	`, userID, topicID); err != nil {
		return err
	}
	_, err := r.q.Exec(ctx, `
		DELETE FROM srs_topic_enrollments
		WHERE user_id = $1 AND topic_id = $2
	`, userID, topicID)
	return err
}

func (r *dbRepository) GetTopicStatus(ctx context.Context, userID, topicID uuid.UUID, dayEndUTC time.Time) (TopicEnrollmentStatus, error) {
	status := TopicEnrollmentStatus{TopicID: topicID}

	var enrolledAt *time.Time
	err := r.q.QueryRow(ctx, `
		SELECT enrolled_at
		FROM srs_topic_enrollments
		WHERE user_id = $1 AND topic_id = $2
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
			COUNT(*) FILTER (WHERE t.is_active AND t.is_visible AND c.introduced_at IS NOT NULL AND c.due_at < $3)::int AS due_cards
		FROM srs_cards c
		JOIN kotoba_topics t ON t.id = c.topic_id
		WHERE c.user_id = $1 AND c.topic_id = $2
	`, userID, topicID, dayEndUTC, MasteryStabilityDays).Scan(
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

func (r *dbRepository) GetSummary(ctx context.Context, userID uuid.UUID, dayStartUTC, dayEndUTC time.Time, dailyNewLimit int) (Summary, error) {
	var dueCount, unintroducedCount, newIntroducedToday, enrolledTopicsCount, totalCards int

	err := r.q.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE t.is_active AND t.is_visible AND c.introduced_at IS NOT NULL AND c.due_at < $3)::int AS due_count,
			COUNT(*) FILTER (WHERE t.is_active AND t.is_visible AND c.introduced_at IS NULL)::int AS unintroduced_count,
			COUNT(*) FILTER (WHERE c.introduced_at >= $2 AND c.introduced_at < $3)::int AS new_introduced_today,
			COUNT(*) FILTER (WHERE t.is_active AND t.is_visible)::int AS total_cards
		FROM srs_cards c
		JOIN kotoba_topics t ON t.id = c.topic_id
		WHERE c.user_id = $1
	`, userID, dayStartUTC, dayEndUTC).Scan(&dueCount, &unintroducedCount, &newIntroducedToday, &totalCards)
	if err != nil {
		return Summary{}, err
	}

	err = r.q.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM srs_topic_enrollments e
		JOIN kotoba_topics t ON t.id = e.topic_id
		WHERE e.user_id = $1 AND t.is_active AND t.is_visible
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
		c.vocabulary_id,
		c.topic_id,
		t.title,
		l.code,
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
		v.kanji,
		v.hiragana,
		v.furigana,
		v.romaji,
		v.translation,
		v.example_japanese,
		v.example_indonesian,
		v.type::text,
		COALESCE(a.bucket, ''),
		COALESCE(a.object_path, '')
	FROM srs_cards c
	JOIN kotoba_topics t ON t.id = c.topic_id
	JOIN levels l ON l.id = t.level_id
	JOIN kotoba_vocabularies v ON v.id = c.vocabulary_id
	LEFT JOIN kotoba_media a ON a.id = v.audio_media_id
`

func scanSessionCardRow(rows pgx.Rows) (SessionCardRow, error) {
	var row SessionCardRow
	var furiganaRaw []byte
	err := rows.Scan(
		&row.VocabularyID,
		&row.TopicID,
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
		&row.AudioBucket,
		&row.AudioPath,
	)
	if err != nil {
		return SessionCardRow{}, err
	}
	row.Furigana = make([]Furigana, 0)
	if len(furiganaRaw) > 0 {
		if err := json.Unmarshal(furiganaRaw, &row.Furigana); err != nil {
			return SessionCardRow{}, err
		}
	}
	return row, nil
}

func (r *dbRepository) GetSessionCards(ctx context.Context, userID uuid.UUID, dayEndUTC time.Time, dueLimit, newLimit int) ([]SessionCardRow, error) {
	result := make([]SessionCardRow, 0)

	if dueLimit > 0 {
		rows, err := r.q.Query(ctx, sessionCardSelect+`
			WHERE c.user_id = $1
			  AND t.is_active AND t.is_visible
			  AND c.introduced_at IS NOT NULL
			  AND c.due_at < $2
			ORDER BY c.due_at ASC, c.vocabulary_id ASC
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
			  AND t.is_active AND t.is_visible
			  AND c.introduced_at IS NULL
			ORDER BY c.added_at ASC, t.order_index ASC, v.order_index ASC, c.vocabulary_id ASC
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

	return result, nil
}

func (r *dbRepository) FindReviewLogByIdempotency(ctx context.Context, userID uuid.UUID, idempotencyKey string) (*ReviewLog, error) {
	var log ReviewLog
	err := r.q.QueryRow(ctx, `
		SELECT
			l.id,
			l.user_id,
			l.vocabulary_id,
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
		LEFT JOIN srs_cards c ON c.user_id = l.user_id AND c.vocabulary_id = l.vocabulary_id
		WHERE l.user_id = $1 AND l.idempotency_key = $2
	`, userID, idempotencyKey).Scan(
		&log.ID,
		&log.UserID,
		&log.VocabularyID,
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
	return &log, nil
}

func (r *dbRepository) LockCardForReview(ctx context.Context, userID, vocabularyID uuid.UUID) (LockedCard, error) {
	var card LockedCard
	err := r.q.QueryRow(ctx, `
		SELECT
			c.user_id,
			c.vocabulary_id,
			c.topic_id,
			t.is_active,
			t.is_visible,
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
		JOIN kotoba_topics t ON t.id = c.topic_id
		WHERE c.user_id = $1 AND c.vocabulary_id = $2
		FOR UPDATE OF c
	`, userID, vocabularyID).Scan(
		&card.UserID,
		&card.VocabularyID,
		&card.TopicID,
		&card.TopicActive,
		&card.TopicVisible,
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
	return card, nil
}

func (r *dbRepository) UpdateCardAndInsertLog(ctx context.Context, userID, vocabularyID uuid.UUID, next CardState, introducedAt time.Time, log ReviewLog) error {
	_, err := r.q.Exec(ctx, `
		UPDATE srs_cards
		SET state = $3,
		    stability = $4,
		    difficulty = $5,
		    elapsed_days = $6,
		    scheduled_days = $7,
		    reps = $8,
		    lapses = $9,
		    due_at = $10,
		    last_review_at = $11,
		    introduced_at = COALESCE(introduced_at, $12)
		WHERE user_id = $1 AND vocabulary_id = $2
	`,
		userID,
		vocabularyID,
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
			id, user_id, vocabulary_id, rating, state_before, state_after,
			stability_after, difficulty_after, scheduled_days, duration_ms,
			reviewed_at, idempotency_key
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`,
		log.ID,
		log.UserID,
		log.VocabularyID,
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
			COUNT(c.vocabulary_id)::int AS enrolled_vocab,
			COUNT(c.vocabulary_id) FILTER (
				WHERE c.introduced_at IS NOT NULL AND NOT (c.state = 2 AND c.stability >= $2)
			)::int AS learning_vocab,
			COUNT(c.vocabulary_id) FILTER (
				WHERE c.state = 2 AND c.stability >= $2
			)::int AS mastered_vocab
		FROM jlpt j
		LEFT JOIN levels l ON l.code = j.code
		LEFT JOIN kotoba_topics t ON t.level_id = l.id AND t.is_active AND t.is_visible
		LEFT JOIN kotoba_vocabularies v ON v.topic_id = t.id
		LEFT JOIN srs_cards c ON c.vocabulary_id = v.id AND c.user_id = $1
		GROUP BY j.code, j.ord
		ORDER BY j.ord ASC
	`, userID, MasteryStabilityDays)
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
