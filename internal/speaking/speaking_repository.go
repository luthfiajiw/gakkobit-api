package speaking

import (
	"context"
	"errors"
	"strings"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	UseTx(tx pgx.Tx) Repository
	GetUserTimezone(ctx context.Context, userID uuid.UUID) (string, error)
	ListLevels(ctx context.Context) ([]LevelRow, error)
	ResolveLevelID(ctx context.Context, code string) (uuid.UUID, error)
	GetDailyUsage(ctx context.Context, userID uuid.UUID, localDay time.Time) (int, error)
	IncrementDailyUsageIfUnderLimit(ctx context.Context, userID uuid.UUID, localDay time.Time, limit int) (int, error)
	UpsertBestScore(ctx context.Context, userID uuid.UUID, sourceType SourceType, itemKey string, levelID *uuid.UUID, overall, accuracy, fluency, completeness float64) (BestScoreRow, bool, error)
	ListBestScoresMap(ctx context.Context, userID uuid.UUID, sourceFilter string) (map[string]BestScoreRow, error)
	ListKotobaShadowingSources(ctx context.Context, levelIDs []uuid.UUID) ([]KotobaShadowingRow, error)
	ListGrammarShadowingSources(ctx context.Context, levelIDs []uuid.UUID) ([]GrammarShadowingRow, error)
	ListReadingShadowingSources(ctx context.Context, levelIDs []uuid.UUID) ([]ReadingShadowingRow, error)
	ListListeningShadowingSources(ctx context.Context, levelIDs []uuid.UUID) ([]ListeningShadowingRow, error)
}

type dbRepository struct {
	q db.Querier
}

func (r *dbRepository) recordSpeakingHistory(ctx context.Context, completion activity.HistoryCompletion, req RecordResultRequest) (bool, error) {
	_, itemKey, _ := strings.Cut(req.ItemKey, ":")
	itemID, _, _ := strings.Cut(itemKey, ":")
	if id, err := uuid.Parse(itemID); err == nil {
		err = r.q.QueryRow(ctx, `
			SELECT v.topic_id, concat_ws(' ', t.title, v.kanji, v.hiragana, v.romaji, v.translation)
			FROM kotoba_vocabularies v JOIN kotoba_topics t ON t.id = v.topic_id WHERE $1 = 'kotoba' AND v.id = $2
			UNION ALL
			SELECT p.id, concat_ws(' ', p.pattern, p.meaning_short)
			FROM grammar_examples e JOIN grammar_points p ON p.id = e.grammar_point_id WHERE $1 = 'grammar' AND e.id = $2
			UNION ALL
			SELECT id, title FROM readings WHERE $1 = 'reading' AND id = $2
			UNION ALL
			SELECT s.id, s.title FROM listening_items i JOIN listening_sets s ON s.id = i.set_id WHERE $1 = 'listening' AND i.id = $2
		`, req.SourceType, id).Scan(&completion.SourceID, &completion.SearchText)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
	}
	return activity.RecordHistory(ctx, r.q, completion)
}

func (r *dbRepository) previousSpeakingScore(ctx context.Context, userID, resultID uuid.UUID, req RecordResultRequest) (float64, error) {
	var score float64
	err := r.q.QueryRow(ctx, `
		SELECT (metadata->>'overall_score')::float8
		FROM learning_activity_logs
		WHERE user_id = $1 AND origin = 'speaking_result' AND record_id = $2
		  AND metadata->>'source_type' = $3 AND metadata->>'item_key' = $4
	`, userID, resultID, req.SourceType, req.ItemKey).Scan(&score)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, FieldErrors{"result_id": "result_id sudah digunakan."}
	}
	return score, err
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &dbRepository{q: pool}
}

func (r *dbRepository) UseTx(tx pgx.Tx) Repository {
	return &dbRepository{q: tx}
}

func (r *dbRepository) GetUserTimezone(ctx context.Context, userID uuid.UUID) (string, error) {
	var tz string
	err := r.q.QueryRow(ctx, `SELECT timezone FROM users WHERE id = $1`, userID).Scan(&tz)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", utils.ErrUserNotFound
		}
		return "", err
	}
	return tz, nil
}

func (r *dbRepository) ListLevels(ctx context.Context) ([]LevelRow, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id, code
		FROM levels
		WHERE code IN ('N5', 'N4', 'N3', 'N2', 'N1')
		  AND is_active = true
		ORDER BY CASE code
			WHEN 'N5' THEN 1
			WHEN 'N4' THEN 2
			WHEN 'N3' THEN 3
			WHEN 'N2' THEN 4
			WHEN 'N1' THEN 5
			ELSE 6
		END
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]LevelRow, 0, 5)
	for rows.Next() {
		var row LevelRow
		if err := rows.Scan(&row.ID, &row.Code); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *dbRepository) ResolveLevelID(ctx context.Context, code string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.q.QueryRow(ctx, `SELECT id FROM levels WHERE code = $1`, code).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, FieldErrors{"level": "Level JLPT tidak ditemukan."}
		}
		return uuid.Nil, err
	}
	return id, nil
}

func (r *dbRepository) GetDailyUsage(ctx context.Context, userID uuid.UUID, localDay time.Time) (int, error) {
	dayStr := localDay.Format("2006-01-02")
	var used int
	err := r.q.QueryRow(ctx, `
		SELECT used_count
		FROM speaking_daily_usage
		WHERE user_id = $1 AND local_day = $2::date
	`, userID, dayStr).Scan(&used)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return used, nil
}

func (r *dbRepository) IncrementDailyUsageIfUnderLimit(ctx context.Context, userID uuid.UUID, localDay time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, ErrQuotaExceeded
	}
	dayStr := localDay.Format("2006-01-02")
	var usedAfter int
	err := r.q.QueryRow(ctx, `
		INSERT INTO speaking_daily_usage (user_id, local_day, used_count, updated_at)
		VALUES ($1, $2::date, 1, now())
		ON CONFLICT (user_id, local_day) DO UPDATE
		SET used_count = speaking_daily_usage.used_count + 1,
		    updated_at = now()
		WHERE speaking_daily_usage.used_count < $3
		RETURNING used_count
	`, userID, dayStr, limit).Scan(&usedAfter)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrQuotaExceeded
		}
		return 0, err
	}
	return usedAfter, nil
}

func (r *dbRepository) UpsertBestScore(
	ctx context.Context,
	userID uuid.UUID,
	sourceType SourceType,
	itemKey string,
	levelID *uuid.UUID,
	overall, accuracy, fluency, completeness float64,
) (BestScoreRow, bool, error) {
	var existing BestScoreRow
	err := r.q.QueryRow(ctx, `
		SELECT best_overall_score, best_accuracy_score, best_fluency_score, best_completeness_score, attempts_count
		FROM speaking_best_scores
		WHERE user_id = $1 AND source_type = $2::speaking_source_type AND item_key = $3
		FOR UPDATE
	`, userID, string(sourceType), itemKey).Scan(
		&existing.BestOverallScore,
		&existing.BestAccuracyScore,
		&existing.BestFluencyScore,
		&existing.BestCompletenessScore,
		&existing.AttemptsCount,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := r.q.Exec(ctx, `
			INSERT INTO speaking_best_scores (
				user_id, source_type, item_key, level_id,
				best_overall_score, best_accuracy_score, best_fluency_score, best_completeness_score,
				attempts_count, last_practiced_at, created_at, updated_at
			) VALUES ($1, $2::speaking_source_type, $3, $4, $5, $6, $7, $8, 1, now(), now(), now())
		`, userID, string(sourceType), itemKey, levelID, overall, accuracy, fluency, completeness); err != nil {
			return BestScoreRow{}, false, err
		}
		return BestScoreRow{
			SourceType:            sourceType,
			ItemKey:               itemKey,
			BestOverallScore:      overall,
			BestAccuracyScore:     accuracy,
			BestFluencyScore:      fluency,
			BestCompletenessScore: completeness,
			AttemptsCount:         1,
		}, true, nil
	}
	if err != nil {
		return BestScoreRow{}, false, err
	}

	existingOverall := roundScore(existing.BestOverallScore)
	isNewBest := roundScore(overall) > existingOverall
	nextOverall := existingOverall
	nextAccuracy := roundScore(existing.BestAccuracyScore)
	nextFluency := roundScore(existing.BestFluencyScore)
	nextCompleteness := roundScore(existing.BestCompletenessScore)
	if isNewBest {
		nextOverall = roundScore(overall)
		nextAccuracy = roundScore(accuracy)
		nextFluency = roundScore(fluency)
		nextCompleteness = roundScore(completeness)
	}
	nextAttempts := existing.AttemptsCount + 1

	if _, err := r.q.Exec(ctx, `
		UPDATE speaking_best_scores
		SET level_id = COALESCE(level_id, $4),
		    best_overall_score = $5,
		    best_accuracy_score = $6,
		    best_fluency_score = $7,
		    best_completeness_score = $8,
		    attempts_count = $9,
		    last_practiced_at = now(),
		    updated_at = now()
		WHERE user_id = $1 AND source_type = $2::speaking_source_type AND item_key = $3
	`, userID, string(sourceType), itemKey, levelID, nextOverall, nextAccuracy, nextFluency, nextCompleteness, nextAttempts); err != nil {
		return BestScoreRow{}, false, err
	}

	return BestScoreRow{
		SourceType:            sourceType,
		ItemKey:               itemKey,
		BestOverallScore:      nextOverall,
		BestAccuracyScore:     nextAccuracy,
		BestFluencyScore:      nextFluency,
		BestCompletenessScore: nextCompleteness,
		AttemptsCount:         nextAttempts,
	}, isNewBest, nil
}

func scoreMapKey(src SourceType, itemKey string) string {
	return string(src) + "|" + itemKey
}

func (r *dbRepository) ListBestScoresMap(ctx context.Context, userID uuid.UUID, sourceFilter string) (map[string]BestScoreRow, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if sourceFilter == "" || sourceFilter == "all" {
		rows, err = r.q.Query(ctx, `
			SELECT source_type::text, item_key, best_overall_score, best_accuracy_score, best_fluency_score, best_completeness_score, attempts_count
			FROM speaking_best_scores
			WHERE user_id = $1
		`, userID)
	} else {
		rows, err = r.q.Query(ctx, `
			SELECT source_type::text, item_key, best_overall_score, best_accuracy_score, best_fluency_score, best_completeness_score, attempts_count
			FROM speaking_best_scores
			WHERE user_id = $1 AND source_type = $2::speaking_source_type
		`, userID, sourceFilter)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]BestScoreRow)
	for rows.Next() {
		var srcStr string
		var row BestScoreRow
		if err := rows.Scan(
			&srcStr,
			&row.ItemKey,
			&row.BestOverallScore,
			&row.BestAccuracyScore,
			&row.BestFluencyScore,
			&row.BestCompletenessScore,
			&row.AttemptsCount,
		); err != nil {
			return nil, err
		}
		row.SourceType = SourceType(srcStr)
		out[scoreMapKey(row.SourceType, row.ItemKey)] = row
	}
	return out, rows.Err()
}

func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

func (r *dbRepository) ListKotobaShadowingSources(ctx context.Context, levelIDs []uuid.UUID) ([]KotobaShadowingRow, error) {
	if len(levelIDs) == 0 {
		return make([]KotobaShadowingRow, 0), nil
	}
	rows, err := r.q.Query(ctx, `
		SELECT
			v.id,
			l.code,
			t.title,
			v.kanji,
			v.hiragana,
			v.furigana,
			v.translation,
			v.example_japanese,
			v.example_indonesian
		FROM kotoba_vocabularies v
		JOIN kotoba_topics t ON t.id = v.topic_id
		JOIN levels l ON l.id = t.level_id
		WHERE t.is_active = true
		  AND t.is_visible = true
		  AND l.is_active = true
		  AND t.level_id = ANY($1::uuid[])
		ORDER BY CASE l.code
			WHEN 'N5' THEN 1
			WHEN 'N4' THEN 2
			WHEN 'N3' THEN 3
			WHEN 'N2' THEN 4
			WHEN 'N1' THEN 5
			ELSE 6
		END, t.order_index ASC, t.id ASC, v.order_index ASC, v.id ASC
	`, uuidStrings(levelIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]KotobaShadowingRow, 0)
	for rows.Next() {
		var row KotobaShadowingRow
		if err := rows.Scan(
			&row.VocabID,
			&row.LevelCode,
			&row.TopicTitle,
			&row.Kanji,
			&row.Hiragana,
			&row.FuriganaJSON,
			&row.Translation,
			&row.ExampleJapanese,
			&row.ExampleIndonesian,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *dbRepository) ListGrammarShadowingSources(ctx context.Context, levelIDs []uuid.UUID) ([]GrammarShadowingRow, error) {
	if len(levelIDs) == 0 {
		return make([]GrammarShadowingRow, 0), nil
	}
	rows, err := r.q.Query(ctx, `
		SELECT
			e.id,
			l.code,
			gp.pattern,
			gp.meaning_short,
			e.japanese,
			e.furigana,
			e.indonesian
		FROM grammar_examples e
		JOIN grammar_points gp ON gp.id = e.grammar_point_id
		JOIN grammar_topics gt ON gt.id = gp.topic_id
		JOIN levels l ON l.id = gp.level_id
		WHERE gt.is_published = true
		  AND gp.is_published = true
		  AND l.is_active = true
		  AND gp.level_id = ANY($1::uuid[])
		ORDER BY CASE l.code
			WHEN 'N5' THEN 1
			WHEN 'N4' THEN 2
			WHEN 'N3' THEN 3
			WHEN 'N2' THEN 4
			WHEN 'N1' THEN 5
			ELSE 6
		END, gt.order_index ASC, gp.order_index ASC, e.order_index ASC, e.id ASC
	`, uuidStrings(levelIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]GrammarShadowingRow, 0)
	for rows.Next() {
		var row GrammarShadowingRow
		if err := rows.Scan(
			&row.ExampleID,
			&row.LevelCode,
			&row.Pattern,
			&row.MeaningShort,
			&row.Japanese,
			&row.FuriganaJSON,
			&row.Indonesian,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *dbRepository) ListReadingShadowingSources(ctx context.Context, levelIDs []uuid.UUID) ([]ReadingShadowingRow, error) {
	if len(levelIDs) == 0 {
		return make([]ReadingShadowingRow, 0), nil
	}
	rows, err := r.q.Query(ctx, `
		SELECT
			r.id,
			l.code,
			r.title,
			r.annotation,
			r.translations
		FROM readings r
		JOIN levels l ON l.id = r.level_id
		WHERE r.is_published = true
		  AND l.is_active = true
		  AND r.level_id = ANY($1::uuid[])
		ORDER BY CASE l.code
			WHEN 'N5' THEN 1
			WHEN 'N4' THEN 2
			WHEN 'N3' THEN 3
			WHEN 'N2' THEN 4
			WHEN 'N1' THEN 5
			ELSE 6
		END, r.order_index ASC, r.id ASC
	`, uuidStrings(levelIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ReadingShadowingRow, 0)
	for rows.Next() {
		var row ReadingShadowingRow
		if err := rows.Scan(
			&row.ReadingID,
			&row.LevelCode,
			&row.Title,
			&row.AnnotationJSON,
			&row.TranslationsJSON,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *dbRepository) ListListeningShadowingSources(ctx context.Context, levelIDs []uuid.UUID) ([]ListeningShadowingRow, error) {
	if len(levelIDs) == 0 {
		return make([]ListeningShadowingRow, 0), nil
	}
	rows, err := r.q.Query(ctx, `
		SELECT
			li.id,
			l.code,
			ls.title,
			li.script,
			COALESCE(lm.bucket, ''),
			COALESCE(lm.object_path, '')
		FROM listening_items li
		JOIN listening_sets ls ON ls.id = li.set_id
		JOIN levels l ON l.id = ls.level_id
		LEFT JOIN listening_media lm ON lm.id = li.audio_media_id AND lm.status = 'ready'
		WHERE ls.is_published = true
		  AND l.is_active = true
		  AND ls.level_id = ANY($1::uuid[])
		ORDER BY CASE l.code
			WHEN 'N5' THEN 1
			WHEN 'N4' THEN 2
			WHEN 'N3' THEN 3
			WHEN 'N2' THEN 4
			WHEN 'N1' THEN 5
			ELSE 6
		END, ls.order_index ASC, ls.id ASC, li.order_index ASC, li.id ASC
	`, uuidStrings(levelIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ListeningShadowingRow, 0)
	for rows.Next() {
		var row ListeningShadowingRow
		if err := rows.Scan(
			&row.ItemID,
			&row.LevelCode,
			&row.SetTitle,
			&row.ScriptJSON,
			&row.AudioBucket,
			&row.AudioObjectPath,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
