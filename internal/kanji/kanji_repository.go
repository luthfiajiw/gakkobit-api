package kanji

import (
	"context"
	"encoding/json"
	"errors"
	"nihon-no-hikari-api/internal/learningaccess"
	"time"

	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/kanastroke"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	UseTx(tx pgx.Tx) Repository
	GetUserTimezone(ctx context.Context, userID uuid.UUID) (string, error)
	ListStudentPaginated(ctx context.Context, f Filter) ([]KanjiSummary, int, error)
	ListAdminPaginated(ctx context.Context, f Filter) ([]AdminKanjiSummary, int, error)
	GetByID(ctx context.Context, id uuid.UUID, admin bool) (AdminKanjiDetail, error)
	ListKotobaExamples(ctx context.Context, character string, levelID *uuid.UUID, limit int) ([]KotobaExample, error)
	ListManualExamples(ctx context.Context, kanjiID uuid.UUID) ([]ManualExample, error)
	LockKanjiVersion(ctx context.Context, id uuid.UUID) (int, error)
	ResolveLevelID(ctx context.Context, code string, levelID *uuid.UUID) (*uuid.UUID, error)
	UpdateKanjiAndExamples(ctx context.Context, id uuid.UUID, levelID *uuid.UUID, in UpdateKanjiInput) error
	ListRadicals(ctx context.Context) ([]Radical, error)
	UpdateRadicalName(ctx context.Context, id int16, nameID string) (Radical, error)
	ListPublishedForSets(ctx context.Context, levelCode string) ([]PublishedSetKanjiRow, error)
	GetSetSRSStats(ctx context.Context, userID uuid.UUID, setIDs []uuid.UUID, dayEndUTC time.Time) (map[uuid.UUID]SetSRSStats, error)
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

func nonNilSlice(s []string) []string {
	if s == nil {
		return make([]string, 0)
	}
	return s
}

func buildRadical(id *int16, char *string, nameID *string, strokeCount *int16) *Radical {
	if id == nil || char == nil || strokeCount == nil {
		return nil
	}
	name := ""
	if nameID != nil {
		name = *nameID
	}
	return &Radical{
		ID:          *id,
		Character:   *char,
		NameID:      name,
		StrokeCount: *strokeCount,
	}
}

func (r *dbRepository) ListStudentPaginated(ctx context.Context, f Filter) ([]KanjiSummary, int, error) {
	const fromWhere = `
		FROM kanji k
		LEFT JOIN levels l ON l.id = k.level_id
		LEFT JOIN kanji_radicals kr ON kr.id = k.radical_id
		WHERE k.is_published = true
		  AND ($3::uuid[] IS NULL OR k.id=ANY($3::uuid[]))
		  AND l.is_active = true
		  AND ($1 = '' OR l.code = $1)
		  AND (
			$2 = ''
			OR k.character = $2
			OR EXISTS (SELECT 1 FROM unnest(k.meanings_id) m WHERE strpos(lower(m), lower($2)) > 0)
			OR EXISTS (SELECT 1 FROM unnest(k.onyomi) o WHERE strpos(lower(o), lower($2)) > 0)
			OR EXISTS (SELECT 1 FROM unnest(k.kunyomi) ku WHERE strpos(lower(ku), lower($2)) > 0)
		  )
	`
	const selectCols = `
		SELECT
			k.id,
			k.character,
			COALESCE(l.code, ''),
			k.order_index,
			k.meanings_id,
			k.onyomi,
			k.kunyomi,
			k.stroke_count,
			kr.id,
			kr.character,
			kr.name_id,
			kr.stroke_count,
			k.frequency,
			(k.stroke_data IS NOT NULL),
			COUNT(*) OVER()::int
	`
	const orderBy = ` ORDER BY COALESCE(l.order_index, 999) ASC, k.order_index ASC, k.id ASC`

	var (
		rows pgx.Rows
		err  error
	)
	if f.Pagination.Paginated {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy+` LIMIT $4 OFFSET $5`, f.Level, f.Search, learningaccess.From(ctx).IDs("kanji"), f.Pagination.Limit, f.Pagination.Offset())
	} else {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy, f.Level, f.Search, learningaccess.From(ctx).IDs("kanji"))
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]KanjiSummary, 0)
	var total int
	for rows.Next() {
		var item KanjiSummary
		var radID *int16
		var radChar, radName *string
		var radStrokes *int16
		if err := rows.Scan(
			&item.ID,
			&item.Character,
			&item.Level,
			&item.OrderIndex,
			&item.MeaningsID,
			&item.Onyomi,
			&item.Kunyomi,
			&item.StrokeCount,
			&radID,
			&radChar,
			&radName,
			&radStrokes,
			&item.Frequency,
			&item.HasStrokeData,
			&total,
		); err != nil {
			return nil, 0, err
		}
		item.MeaningsID = nonNilSlice(item.MeaningsID)
		item.Onyomi = nonNilSlice(item.Onyomi)
		item.Kunyomi = nonNilSlice(item.Kunyomi)
		item.Radical = buildRadical(radID, radChar, radName, radStrokes)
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

func (r *dbRepository) ListAdminPaginated(ctx context.Context, f Filter) ([]AdminKanjiSummary, int, error) {
	const fromWhere = `
		FROM kanji k
		LEFT JOIN levels l ON l.id = k.level_id
		LEFT JOIN kanji_radicals kr ON kr.id = k.radical_id
		WHERE ($1 = '' OR l.code = $1)
		  AND (
			$2 = '' OR $2 = 'all'
			OR ($2 = 'published' AND k.is_published = true)
			OR ($2 = 'draft' AND k.is_published = false)
		  )
		  AND (
			$3 = ''
			OR k.character = $3
			OR EXISTS (SELECT 1 FROM unnest(k.meanings_id) m WHERE strpos(lower(m), lower($3)) > 0)
			OR EXISTS (SELECT 1 FROM unnest(k.meanings_en) me WHERE strpos(lower(me), lower($3)) > 0)
			OR EXISTS (SELECT 1 FROM unnest(k.onyomi) o WHERE strpos(lower(o), lower($3)) > 0)
			OR EXISTS (SELECT 1 FROM unnest(k.kunyomi) ku WHERE strpos(lower(ku), lower($3)) > 0)
		  )
	`
	const selectCols = `
		SELECT
			k.id,
			k.character,
			COALESCE(l.code, ''),
			k.level_id,
			k.order_index,
			k.meanings_id,
			k.meanings_en,
			k.onyomi,
			k.kunyomi,
			k.stroke_count,
			kr.id,
			kr.character,
			kr.name_id,
			kr.stroke_count,
			k.frequency,
			(k.stroke_data IS NOT NULL),
			k.source_version,
			k.is_published,
			k.version,
			k.created_at,
			k.updated_at,
			COUNT(*) OVER()::int
	`
	const orderBy = ` ORDER BY COALESCE(l.order_index, 999) ASC, k.order_index ASC, k.id ASC`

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

	items := make([]AdminKanjiSummary, 0)
	var total int
	for rows.Next() {
		var item AdminKanjiSummary
		var radID *int16
		var radChar, radName *string
		var radStrokes *int16
		if err := rows.Scan(
			&item.ID,
			&item.Character,
			&item.Level,
			&item.LevelID,
			&item.OrderIndex,
			&item.MeaningsID,
			&item.MeaningsEN,
			&item.Onyomi,
			&item.Kunyomi,
			&item.StrokeCount,
			&radID,
			&radChar,
			&radName,
			&radStrokes,
			&item.Frequency,
			&item.HasStrokeData,
			&item.SourceVersion,
			&item.IsPublished,
			&item.Version,
			&item.CreatedAt,
			&item.UpdatedAt,
			&total,
		); err != nil {
			return nil, 0, err
		}
		item.MeaningsID = nonNilSlice(item.MeaningsID)
		item.MeaningsEN = nonNilSlice(item.MeaningsEN)
		item.Onyomi = nonNilSlice(item.Onyomi)
		item.Kunyomi = nonNilSlice(item.Kunyomi)
		item.Radical = buildRadical(radID, radChar, radName, radStrokes)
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

func (r *dbRepository) GetByID(ctx context.Context, id uuid.UUID, admin bool) (AdminKanjiDetail, error) {
	var detail AdminKanjiDetail
	var radID *int16
	var radChar, radName *string
	var radStrokes *int16
	var strokeRaw []byte

	err := r.q.QueryRow(ctx, `
		SELECT
			k.id,
			k.character,
			COALESCE(l.code, ''),
			k.level_id,
			k.order_index,
			k.meanings_id,
			k.meanings_en,
			k.onyomi,
			k.kunyomi,
			k.stroke_count,
			kr.id,
			kr.character,
			kr.name_id,
			kr.stroke_count,
			k.frequency,
			k.stroke_data,
			k.source_version,
			k.is_published,
			k.version,
			k.created_at,
			k.updated_at
		FROM kanji k
		LEFT JOIN levels l ON l.id = k.level_id
		LEFT JOIN kanji_radicals kr ON kr.id = k.radical_id
		WHERE k.id = $1 AND ($2 OR (k.is_published = true AND COALESCE(l.is_active, false) = true))
	`, id, admin).Scan(
		&detail.ID,
		&detail.Character,
		&detail.Level,
		&detail.LevelID,
		&detail.OrderIndex,
		&detail.MeaningsID,
		&detail.MeaningsEN,
		&detail.Onyomi,
		&detail.Kunyomi,
		&detail.StrokeCount,
		&radID,
		&radChar,
		&radName,
		&radStrokes,
		&detail.Frequency,
		&strokeRaw,
		&detail.SourceVersion,
		&detail.IsPublished,
		&detail.Version,
		&detail.CreatedAt,
		&detail.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AdminKanjiDetail{}, ErrNotFound
		}
		return AdminKanjiDetail{}, err
	}

	detail.MeaningsID = nonNilSlice(detail.MeaningsID)
	detail.MeaningsEN = nonNilSlice(detail.MeaningsEN)
	detail.Onyomi = nonNilSlice(detail.Onyomi)
	detail.Kunyomi = nonNilSlice(detail.Kunyomi)
	detail.Radical = buildRadical(radID, radChar, radName, radStrokes)
	if len(strokeRaw) > 0 {
		var sd kanastroke.Data
		if err := json.Unmarshal(strokeRaw, &sd); err != nil {
			return AdminKanjiDetail{}, err
		}
		detail.StrokeData = &sd
		detail.HasStrokeData = true
	}
	detail.KotobaExamples = make([]KotobaExample, 0)
	detail.ManualExamples = make([]ManualExample, 0)
	return detail, nil
}

func (r *dbRepository) ListKotobaExamples(ctx context.Context, character string, levelID *uuid.UUID, limit int) ([]KotobaExample, error) {
	if limit <= 0 {
		limit = MaxKotobaExamples
	}
	rows, err := r.q.Query(ctx, `
		SELECT
			v.id,
			t.id,
			t.title,
			v.kanji,
			v.hiragana,
			v.furigana,
			v.romaji,
			v.translation,
			l.code
		FROM kotoba_vocabularies v
		JOIN kotoba_topics t ON t.id = v.topic_id
		JOIN levels l ON l.id = t.level_id
		WHERE t.is_active = true
		  AND t.is_visible = true
		  AND POSITION($1 IN v.kanji) > 0
		ORDER BY
			CASE WHEN $2::uuid IS NOT NULL AND t.level_id = $2 THEN 0 ELSE 1 END ASC,
			l.order_index ASC,
			t.order_index ASC,
			v.order_index ASC,
			v.id ASC
		LIMIT $3
	`, character, levelID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	examples := make([]KotobaExample, 0)
	for rows.Next() {
		var ex KotobaExample
		var furiganaRaw []byte
		if err := rows.Scan(
			&ex.VocabularyID,
			&ex.TopicID,
			&ex.TopicTitle,
			&ex.Kanji,
			&ex.Hiragana,
			&furiganaRaw,
			&ex.Romaji,
			&ex.Translation,
			&ex.Level,
		); err != nil {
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return examples, nil
}

func (r *dbRepository) ListManualExamples(ctx context.Context, kanjiID uuid.UUID) ([]ManualExample, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id, word, reading, furigana, meaning_id, order_index
		FROM kanji_examples
		WHERE kanji_id = $1
		ORDER BY order_index ASC, id ASC
	`, kanjiID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	examples := make([]ManualExample, 0)
	for rows.Next() {
		var ex ManualExample
		var furiganaRaw []byte
		if err := rows.Scan(&ex.ID, &ex.Word, &ex.Reading, &furiganaRaw, &ex.MeaningID, &ex.OrderIndex); err != nil {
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return examples, nil
}

func (r *dbRepository) LockKanjiVersion(ctx context.Context, id uuid.UUID) (int, error) {
	var version int
	err := r.q.QueryRow(ctx, `SELECT version FROM kanji WHERE id = $1 FOR UPDATE`, id).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return version, nil
}

func (r *dbRepository) ResolveLevelID(ctx context.Context, code string, levelID *uuid.UUID) (*uuid.UUID, error) {
	if code != "" {
		var id uuid.UUID
		err := r.q.QueryRow(ctx, `SELECT id FROM levels WHERE code = $1`, code).Scan(&id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, FieldErrors{"level": "Level belum tersedia."}
			}
			return nil, err
		}
		return &id, nil
	}
	if levelID != nil {
		var id uuid.UUID
		err := r.q.QueryRow(ctx, `SELECT id FROM levels WHERE id = $1`, *levelID).Scan(&id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, FieldErrors{"level_id": "Level tidak ditemukan."}
			}
			return nil, err
		}
		return &id, nil
	}
	return nil, nil
}

func (r *dbRepository) UpdateKanjiAndExamples(ctx context.Context, id uuid.UUID, levelID *uuid.UUID, in UpdateKanjiInput) error {
	tag, err := r.q.Exec(ctx, `
		UPDATE kanji
		SET level_id = $2,
		    order_index = $3,
		    meanings_id = $4,
		    onyomi = $5,
		    kunyomi = $6,
		    radical_id = $7,
		    frequency = $8,
		    is_published = $9,
		    version = version + 1,
		    updated_at = now()
		WHERE id = $1 AND version = $10
	`,
		id,
		levelID,
		in.OrderIndex,
		in.MeaningsID,
		in.Onyomi,
		in.Kunyomi,
		in.RadicalID,
		in.Frequency,
		in.IsPublished,
		in.Version,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}

	if _, err := r.q.Exec(ctx, `DELETE FROM kanji_examples WHERE kanji_id = $1`, id); err != nil {
		return err
	}
	for i, ex := range in.ManualExamples {
		furiganaRaw, err := json.Marshal(ex.Furigana)
		if err != nil {
			return err
		}
		orderIdx := ex.OrderIndex
		if orderIdx <= 0 {
			orderIdx = i + 1
		}
		if _, err := r.q.Exec(ctx, `
			INSERT INTO kanji_examples (id, kanji_id, word, reading, furigana, meaning_id, order_index)
			VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)
		`, uuid.New(), id, ex.Word, ex.Reading, string(furiganaRaw), ex.MeaningID, orderIdx); err != nil {
			return err
		}
	}
	return nil
}

func (r *dbRepository) ListRadicals(ctx context.Context) ([]Radical, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id, character, name_id, stroke_count, created_at, updated_at
		FROM kanji_radicals
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	radicals := make([]Radical, 0, 214)
	for rows.Next() {
		var rad Radical
		var createdAt, updatedAt time.Time
		if err := rows.Scan(&rad.ID, &rad.Character, &rad.NameID, &rad.StrokeCount, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		rad.CreatedAt = &createdAt
		rad.UpdatedAt = &updatedAt
		radicals = append(radicals, rad)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return radicals, nil
}

func (r *dbRepository) UpdateRadicalName(ctx context.Context, id int16, nameID string) (Radical, error) {
	var rad Radical
	var createdAt, updatedAt time.Time
	err := r.q.QueryRow(ctx, `
		UPDATE kanji_radicals
		SET name_id = $2, updated_at = now()
		WHERE id = $1
		RETURNING id, character, name_id, stroke_count, created_at, updated_at
	`, id, nameID).Scan(&rad.ID, &rad.Character, &rad.NameID, &rad.StrokeCount, &createdAt, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Radical{}, ErrRadicalNotFound
		}
		return Radical{}, err
	}
	rad.CreatedAt = &createdAt
	rad.UpdatedAt = &updatedAt
	return rad, nil
}

func (r *dbRepository) ListPublishedForSets(ctx context.Context, levelCode string) ([]PublishedSetKanjiRow, error) {
	rows, err := r.q.Query(ctx, `
		WITH jlpt(code, ord) AS (
			VALUES ('N5', 1), ('N4', 2), ('N3', 3), ('N2', 4), ('N1', 5)
		)
		SELECT
			k.id,
			k.level_id,
			l.code,
			k.character,
			k.meanings_id
		FROM kanji k
		JOIN levels l ON l.id = k.level_id
		JOIN jlpt j ON j.code = l.code
		WHERE k.is_published = true
		  AND l.is_active = true
		  AND ($1 = '' OR l.code = $1)
		ORDER BY j.ord ASC, k.order_index ASC, k.id ASC
	`, levelCode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]PublishedSetKanjiRow, 0)
	for rows.Next() {
		var row PublishedSetKanjiRow
		if err := rows.Scan(&row.ID, &row.LevelID, &row.LevelCode, &row.Character, &row.MeaningsID); err != nil {
			return nil, err
		}
		row.MeaningsID = nonNilSlice(row.MeaningsID)
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *dbRepository) GetSetSRSStats(ctx context.Context, userID uuid.UUID, setIDs []uuid.UUID, dayEndUTC time.Time) (map[uuid.UUID]SetSRSStats, error) {
	stats := make(map[uuid.UUID]SetSRSStats, len(setIDs))
	if len(setIDs) == 0 {
		return stats, nil
	}

	idStrings := make([]string, len(setIDs))
	for i, id := range setIDs {
		idStrings[i] = id.String()
	}

	enrollRows, err := r.q.Query(ctx, `
		SELECT source_id, enrolled_at
		FROM srs_enrollments
		WHERE user_id = $1
		  AND source_type = 'kanji_set'
		  AND source_id = ANY($2::uuid[])
	`, userID, idStrings)
	if err != nil {
		return nil, err
	}
	for enrollRows.Next() {
		var sourceID uuid.UUID
		var enrolledAt time.Time
		if err := enrollRows.Scan(&sourceID, &enrolledAt); err != nil {
			enrollRows.Close()
			return nil, err
		}
		t := enrolledAt
		stats[sourceID] = SetSRSStats{
			SetID:      sourceID,
			Enrolled:   true,
			EnrolledAt: &t,
		}
	}
	if err := enrollRows.Err(); err != nil {
		enrollRows.Close()
		return nil, err
	}
	enrollRows.Close()

	cardRows, err := r.q.Query(ctx, `
		SELECT
			c.source_id,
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
		  AND c.source_id = ANY($2::uuid[])
		GROUP BY c.source_id
	`, userID, idStrings, dayEndUTC, MasteryStabilityDays)
	if err != nil {
		return nil, err
	}
	defer cardRows.Close()

	for cardRows.Next() {
		var sourceID uuid.UUID
		var total, newC, learning, review, mastered, due int
		if err := cardRows.Scan(&sourceID, &total, &newC, &learning, &review, &mastered, &due); err != nil {
			return nil, err
		}
		st := stats[sourceID]
		st.SetID = sourceID
		st.TotalCards = total
		st.NewCards = newC
		st.LearningCards = learning
		st.ReviewCards = review
		st.MasteredCards = mastered
		st.DueCards = due
		stats[sourceID] = st
	}
	if err := cardRows.Err(); err != nil {
		return nil, err
	}
	return stats, nil
}
