package reading

import (
	"context"
	"encoding/json"
	"errors"
	"nihon-no-hikari-api/internal/learningaccess"
	"time"
	"unicode/utf8"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/jatokenizer"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	UseTx(tx pgx.Tx) Repository
	GetUserTimezone(ctx context.Context, userID uuid.UUID) (string, error)
	ResolveLevelID(ctx context.Context, code string, levelID *uuid.UUID) (uuid.UUID, error)
	LookupGlosses(ctx context.Context, terms []string) (map[string]GlossMatch, error)

	// Student queries
	ListStudentPaginated(ctx context.Context, userID uuid.UUID, localDay time.Time, f Filter) ([]ReadingSummary, int, error)
	GetStudentDetail(ctx context.Context, userID uuid.UUID, localDay time.Time, id uuid.UUID) (ReadingDetail, uuid.UUID, error)
	ListQuestionsByReadingID(ctx context.Context, readingID uuid.UUID) ([]ReadingQuestion, error)

	// Admin queries
	ListAdminPaginated(ctx context.Context, f Filter) ([]AdminReadingSummary, int, error)
	GetAdminDetail(ctx context.Context, id uuid.UUID) (AdminReadingDetail, error)
	LockReadingForUpdate(ctx context.Context, id uuid.UUID) (version int, existingBodyRaw string, existingOverrides []TokenOverride, err error)
	CreateReadingAndQuestions(ctx context.Context, id, levelID uuid.UUID, in ReadingInput, stored StoredAnnotation) error
	UpdateReadingAndQuestions(ctx context.Context, id, levelID uuid.UUID, in ReadingInput, stored StoredAnnotation) error
	DeleteReading(ctx context.Context, id uuid.UUID) error
}

type dbRepository struct {
	q db.Querier
}

func (r *dbRepository) recordReadingHistory(ctx context.Context, completion activity.HistoryCompletion) (bool, error) {
	return activity.RecordHistory(ctx, r.q, completion)
}

func (r *dbRepository) previousReadingResult(ctx context.Context, userID, readingID, completionID uuid.UUID) (CheckAnswersData, bool, error) {
	var result CheckAnswersData
	err := r.q.QueryRow(ctx, `
		SELECT receipt FROM learning_activity_logs
		WHERE user_id = $1 AND origin = 'reading_quiz' AND source_id = $2 AND record_id = $3
	`, userID, readingID, completionID).Scan(&result)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, false, nil
	}
	return result, err == nil, err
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
			return "Asia/Jakarta", nil
		}
		return "", err
	}
	return tz, nil
}

func (r *dbRepository) ResolveLevelID(ctx context.Context, code string, levelID *uuid.UUID) (uuid.UUID, error) {
	if code != "" {
		var id uuid.UUID
		err := r.q.QueryRow(ctx, `SELECT id FROM levels WHERE code = $1`, code).Scan(&id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return uuid.Nil, FieldErrors{"level": "Level belum tersedia."}
			}
			return uuid.Nil, err
		}
		return id, nil
	}
	if levelID != nil {
		var id uuid.UUID
		err := r.q.QueryRow(ctx, `SELECT id FROM levels WHERE id = $1`, *levelID).Scan(&id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return uuid.Nil, FieldErrors{"level_id": "Level tidak ditemukan."}
			}
			return uuid.Nil, err
		}
		return id, nil
	}
	return uuid.Nil, FieldErrors{"level": "Level JLPT wajib dipilih."}
}

func (r *dbRepository) LookupGlosses(ctx context.Context, terms []string) (map[string]GlossMatch, error) {
	result := make(map[string]GlossMatch, len(terms))
	if len(terms) == 0 {
		return result, nil
	}

	rows, err := r.q.Query(ctx, `
		SELECT v.id, v.kanji, v.hiragana, v.translation
		FROM kotoba_vocabularies v
		JOIN kotoba_topics t ON t.id = v.topic_id
		JOIN levels l ON l.id = t.level_id
		WHERE t.is_active = true
		  AND t.is_visible = true
		  AND (v.kanji = ANY($1) OR v.hiragana = ANY($1))
		ORDER BY l.order_index ASC, t.order_index ASC, v.order_index ASC, v.id ASC
	`, terms)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var vocabID uuid.UUID
		var kanjiText, hiragana, translation string
		if err := rows.Scan(&vocabID, &kanjiText, &hiragana, &translation); err != nil {
			rows.Close()
			return nil, err
		}
		idCopy := vocabID
		if kanjiText != "" {
			if _, exists := result[kanjiText]; !exists {
				result[kanjiText] = GlossMatch{GlossID: translation, VocabularyID: &idCopy}
			}
		}
		if hiragana != "" {
			if _, exists := result[hiragana]; !exists {
				result[hiragana] = GlossMatch{GlossID: translation, VocabularyID: &idCopy}
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	// Fallback for unmatched single kanji characters using published kanji meanings_id.
	unmatchedKanji := make([]string, 0)
	for _, term := range terms {
		if _, found := result[term]; found {
			continue
		}
		if utf8.RuneCountInString(term) == 1 && jatokenizer.ContainsKanji(term) {
			unmatchedKanji = append(unmatchedKanji, term)
		}
	}
	if len(unmatchedKanji) > 0 {
		kRows, err := r.q.Query(ctx, `
			SELECT character, meanings_id[1]
			FROM kanji
			WHERE is_published = true
			  AND character = ANY($1)
			  AND array_length(meanings_id, 1) > 0
		`, unmatchedKanji)
		if err != nil {
			return nil, err
		}
		for kRows.Next() {
			var ch, meaning string
			if err := kRows.Scan(&ch, &meaning); err != nil {
				kRows.Close()
				return nil, err
			}
			if _, exists := result[ch]; !exists && meaning != "" {
				result[ch] = GlossMatch{GlossID: meaning}
			}
		}
		if err := kRows.Err(); err != nil {
			kRows.Close()
			return nil, err
		}
		kRows.Close()
	}

	return result, nil
}

func decodeStoredAnnotation(raw []byte) (StoredAnnotation, error) {
	stored := StoredAnnotation{
		Paragraphs: make([]Paragraph, 0),
		Overrides:  make([]TokenOverride, 0),
	}
	if len(raw) == 0 {
		return stored, nil
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return StoredAnnotation{}, err
	}
	if stored.Paragraphs == nil {
		stored.Paragraphs = make([]Paragraph, 0)
	}
	if stored.Overrides == nil {
		stored.Overrides = make([]TokenOverride, 0)
	}
	return stored, nil
}

func decodeTranslations(raw []byte) ([]string, error) {
	out := make([]string, 0)
	if len(raw) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = make([]string, 0)
	}
	return out, nil
}

func (r *dbRepository) ListStudentPaginated(ctx context.Context, userID uuid.UUID, localDay time.Time, f Filter) ([]ReadingSummary, int, error) {
	dayStr := localDay.UTC().Format("2006-01-02")
	const fromWhere = `
		FROM readings r
		JOIN levels l ON l.id = r.level_id
		WHERE r.is_published = true
		  AND ($5::uuid[] IS NULL OR r.id=ANY($5::uuid[]))
		  AND l.is_active = true
		  AND ($1 = '' OR l.code = $1)
		  AND ($2 = '' OR strpos(lower(r.title || ' ' || r.body_raw), lower($2)) > 0)
	`
	const selectCols = `
		SELECT
			r.id,
			r.title,
			l.code,
			r.level_id,
			r.order_index,
			r.body_raw,
			COALESCE(jsonb_array_length(r.annotation->'paragraphs'), 0)::int,
			(SELECT COUNT(*)::int FROM reading_questions rq WHERE rq.reading_id = r.id),
			EXISTS (
				SELECT 1 FROM activity_events ae
				WHERE ae.user_id = $3 AND ae.kind = 'reading_complete' AND ae.ref_id = r.id
			),
			EXISTS (
				SELECT 1 FROM activity_events ae
				WHERE ae.user_id = $3 AND ae.kind = 'reading_complete' AND ae.ref_id = r.id AND ae.local_day = $4::date
			),
			COUNT(*) OVER()::int
	`
	const orderBy = ` ORDER BY l.order_index ASC, r.order_index ASC, r.id ASC`

	var (
		rows pgx.Rows
		err  error
	)
	if f.Pagination.Paginated {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy+` LIMIT $6 OFFSET $7`, f.Level, f.Search, userID, dayStr, learningaccess.From(ctx).IDs("reading"), f.Pagination.Limit, f.Pagination.Offset())
	} else {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy, f.Level, f.Search, userID, dayStr, learningaccess.From(ctx).IDs("reading"))
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]ReadingSummary, 0)
	var total int
	for rows.Next() {
		var item ReadingSummary
		var bodyRaw string
		if err := rows.Scan(
			&item.ID, &item.Title, &item.Level, &item.levelID, &item.OrderIndex,
			&bodyRaw, &item.ParagraphCount, &item.QuestionCount,
			&item.CompletedEver, &item.CompletedToday, &total,
		); err != nil {
			return nil, 0, err
		}
		item.CharCount = CountNonSpaceRunes(bodyRaw)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(items) == 0 && f.Pagination.Paginated && f.Pagination.Offset() > 0 {
		if err := r.q.QueryRow(ctx, `SELECT COUNT(*)::int `+fromWhere, f.Level, f.Search).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	return items, total, nil
}

func (r *dbRepository) GetStudentDetail(ctx context.Context, userID uuid.UUID, localDay time.Time, id uuid.UUID) (ReadingDetail, uuid.UUID, error) {
	dayStr := localDay.UTC().Format("2006-01-02")
	var detail ReadingDetail
	var levelID uuid.UUID
	var annotationRaw, translationsRaw []byte

	err := r.q.QueryRow(ctx, `
		SELECT
			r.id,
			r.title,
			l.code,
			r.level_id,
			r.order_index,
			r.body_raw,
			r.annotation,
			r.translations,
			EXISTS (
				SELECT 1 FROM activity_events ae
				WHERE ae.user_id = $1 AND ae.kind = 'reading_complete' AND ae.ref_id = r.id
			),
			EXISTS (
				SELECT 1 FROM activity_events ae
				WHERE ae.user_id = $1 AND ae.kind = 'reading_complete' AND ae.ref_id = r.id AND ae.local_day = $2::date
			),
			r.created_at,
			r.updated_at
		FROM readings r
		JOIN levels l ON l.id = r.level_id
		WHERE r.id = $3 AND r.is_published = true AND l.is_active = true
	`, userID, dayStr, id).Scan(
		&detail.ID, &detail.Title, &detail.Level, &levelID, &detail.OrderIndex,
		&detail.BodyRaw, &annotationRaw, &translationsRaw,
		&detail.CompletedEver, &detail.CompletedToday,
		&detail.CreatedAt, &detail.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ReadingDetail{}, uuid.Nil, ErrNotFound
		}
		return ReadingDetail{}, uuid.Nil, err
	}

	stored, err := decodeStoredAnnotation(annotationRaw)
	if err != nil {
		return ReadingDetail{}, uuid.Nil, err
	}
	translations, err := decodeTranslations(translationsRaw)
	if err != nil {
		return ReadingDetail{}, uuid.Nil, err
	}

	detail.CharCount = CountNonSpaceRunes(detail.BodyRaw)
	detail.Annotation = Annotation{Paragraphs: stored.Paragraphs}
	detail.Translations = translations
	detail.Questions = make([]ReadingQuestion, 0)
	return detail, levelID, nil
}

func (r *dbRepository) ListQuestionsByReadingID(ctx context.Context, readingID uuid.UUID) ([]ReadingQuestion, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id, prompt_text, options, correct_index, explanation, order_index
		FROM reading_questions
		WHERE reading_id = $1
		ORDER BY order_index ASC, id ASC
	`, readingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	questions := make([]ReadingQuestion, 0)
	for rows.Next() {
		var q ReadingQuestion
		var optionsRaw []byte
		if err := rows.Scan(&q.ID, &q.PromptText, &optionsRaw, &q.CorrectIndex, &q.Explanation, &q.OrderIndex); err != nil {
			return nil, err
		}
		q.Options = make([]QuestionOption, 0)
		if len(optionsRaw) > 0 {
			if err := json.Unmarshal(optionsRaw, &q.Options); err != nil {
				return nil, err
			}
		}
		questions = append(questions, q)
	}
	return questions, rows.Err()
}

func (r *dbRepository) ListAdminPaginated(ctx context.Context, f Filter) ([]AdminReadingSummary, int, error) {
	const fromWhere = `
		FROM readings r
		JOIN levels l ON l.id = r.level_id
		WHERE ($1 = '' OR l.code = $1)
		  AND (
			$2 = '' OR $2 = 'all'
			OR ($2 = 'published' AND r.is_published = true)
			OR ($2 = 'draft' AND r.is_published = false)
		  )
		  AND ($3 = '' OR strpos(lower(r.title || ' ' || r.body_raw), lower($3)) > 0)
	`
	const selectCols = `
		SELECT
			r.id,
			r.title,
			l.code,
			r.level_id,
			r.order_index,
			r.body_raw,
			COALESCE(jsonb_array_length(r.annotation->'paragraphs'), 0)::int,
			(SELECT COUNT(*)::int FROM reading_questions rq WHERE rq.reading_id = r.id),
			r.is_published,
			r.version,
			r.created_at,
			r.updated_at,
			COUNT(*) OVER()::int
	`
	const orderBy = ` ORDER BY l.order_index ASC, r.order_index ASC, r.id ASC`

	var (
		rows pgx.Rows
		err  error
	)
	if f.Pagination.Paginated {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy+` LIMIT $4 OFFSET $5`, f.Level, f.Status, f.Search, f.Pagination.Limit, f.Pagination.Offset())
	} else {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy, f.Level, f.Status, f.Search)
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]AdminReadingSummary, 0)
	var total int
	for rows.Next() {
		var item AdminReadingSummary
		var bodyRaw string
		if err := rows.Scan(
			&item.ID, &item.Title, &item.Level, &item.LevelID, &item.OrderIndex,
			&bodyRaw, &item.ParagraphCount, &item.QuestionCount,
			&item.IsPublished, &item.Version, &item.CreatedAt, &item.UpdatedAt, &total,
		); err != nil {
			return nil, 0, err
		}
		item.CharCount = CountNonSpaceRunes(bodyRaw)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(items) == 0 && f.Pagination.Paginated && f.Pagination.Offset() > 0 {
		if err := r.q.QueryRow(ctx, `SELECT COUNT(*)::int `+fromWhere, f.Level, f.Status, f.Search).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	return items, total, nil
}

func (r *dbRepository) GetAdminDetail(ctx context.Context, id uuid.UUID) (AdminReadingDetail, error) {
	var detail AdminReadingDetail
	var annotationRaw, translationsRaw []byte

	err := r.q.QueryRow(ctx, `
		SELECT
			r.id,
			r.title,
			l.code,
			r.level_id,
			r.order_index,
			r.body_raw,
			r.annotation,
			r.translations,
			r.is_published,
			r.version,
			r.created_at,
			r.updated_at
		FROM readings r
		JOIN levels l ON l.id = r.level_id
		WHERE r.id = $1
	`, id).Scan(
		&detail.ID, &detail.Title, &detail.Level, &detail.LevelID, &detail.OrderIndex,
		&detail.BodyRaw, &annotationRaw, &translationsRaw,
		&detail.IsPublished, &detail.Version, &detail.CreatedAt, &detail.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AdminReadingDetail{}, ErrNotFound
		}
		return AdminReadingDetail{}, err
	}

	stored, err := decodeStoredAnnotation(annotationRaw)
	if err != nil {
		return AdminReadingDetail{}, err
	}
	translations, err := decodeTranslations(translationsRaw)
	if err != nil {
		return AdminReadingDetail{}, err
	}

	detail.CharCount = CountNonSpaceRunes(detail.BodyRaw)
	detail.ParagraphCount = len(stored.Paragraphs)
	detail.Annotation = Annotation{Paragraphs: stored.Paragraphs}
	detail.TokenOverrides = stored.Overrides
	detail.Translations = translations
	detail.Questions = make([]ReadingQuestion, 0)
	return detail, nil
}

func (r *dbRepository) LockReadingForUpdate(ctx context.Context, id uuid.UUID) (int, string, []TokenOverride, error) {
	var version int
	var bodyRaw string
	var annotationRaw []byte
	err := r.q.QueryRow(ctx, `SELECT version, body_raw, annotation FROM readings WHERE id = $1 FOR UPDATE`, id).Scan(&version, &bodyRaw, &annotationRaw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", nil, ErrNotFound
		}
		return 0, "", nil, err
	}
	stored, err := decodeStoredAnnotation(annotationRaw)
	if err != nil {
		return 0, "", nil, err
	}
	return version, bodyRaw, stored.Overrides, nil
}

func (r *dbRepository) insertQuestions(ctx context.Context, readingID uuid.UUID, questions []QuestionInput) error {
	for i, q := range questions {
		optionsRaw, err := json.Marshal(q.Options)
		if err != nil {
			return err
		}
		orderIdx := q.OrderIndex
		if orderIdx <= 0 {
			orderIdx = i + 1
		}
		if _, err := r.q.Exec(ctx, `
			INSERT INTO reading_questions (id, reading_id, prompt_text, options, correct_index, explanation, order_index)
			VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7)
		`, uuid.New(), readingID, q.PromptText, string(optionsRaw), q.CorrectIndex, q.Explanation, orderIdx); err != nil {
			return err
		}
	}
	return nil
}

func (r *dbRepository) CreateReadingAndQuestions(ctx context.Context, id, levelID uuid.UUID, in ReadingInput, stored StoredAnnotation) error {
	annotationRaw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	translationsRaw, err := json.Marshal(in.Translations)
	if err != nil {
		return err
	}
	if _, err := r.q.Exec(ctx, `
		INSERT INTO readings (id, title, level_id, order_index, body_raw, annotation, translations, is_published)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8)
	`, id, in.Title, levelID, in.OrderIndex, in.BodyRaw, string(annotationRaw), string(translationsRaw), in.IsPublished); err != nil {
		return err
	}
	return r.insertQuestions(ctx, id, in.Questions)
}

func (r *dbRepository) UpdateReadingAndQuestions(ctx context.Context, id, levelID uuid.UUID, in ReadingInput, stored StoredAnnotation) error {
	annotationRaw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	translationsRaw, err := json.Marshal(in.Translations)
	if err != nil {
		return err
	}
	tag, err := r.q.Exec(ctx, `
		UPDATE readings
		SET title = $2,
		    level_id = $3,
		    order_index = $4,
		    body_raw = $5,
		    annotation = $6::jsonb,
		    translations = $7::jsonb,
		    is_published = $8,
		    version = version + 1,
		    updated_at = now()
		WHERE id = $1 AND version = $9
	`, id, in.Title, levelID, in.OrderIndex, in.BodyRaw, string(annotationRaw), string(translationsRaw), in.IsPublished, in.Version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}

	if _, err := r.q.Exec(ctx, `DELETE FROM reading_questions WHERE reading_id = $1`, id); err != nil {
		return err
	}
	return r.insertQuestions(ctx, id, in.Questions)
}

func (r *dbRepository) DeleteReading(ctx context.Context, id uuid.UUID) error {
	tag, err := r.q.Exec(ctx, `DELETE FROM readings WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
