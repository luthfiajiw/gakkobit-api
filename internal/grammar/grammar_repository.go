package grammar

import (
	"context"
	"encoding/json"
	"errors"
	"nihon-no-hikari-api/internal/learningaccess"
	"time"

	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	UseTx(tx pgx.Tx) Repository
	GetUserTimezone(ctx context.Context, userID uuid.UUID) (string, error)
	ResolveLevelID(ctx context.Context, code string, levelID *uuid.UUID) (uuid.UUID, error)

	// Student queries
	ListStudentTopics(ctx context.Context, f TopicFilter) ([]TopicSummary, error)
	GetStudentTopic(ctx context.Context, id uuid.UUID) (TopicDetail, uuid.UUID, error)
	ListTopicSRSStats(ctx context.Context, userID uuid.UUID, topicIDs []uuid.UUID, dayEndUTC time.Time) (map[uuid.UUID]TopicSRSStats, error)
	ListStudentPointsPaginated(ctx context.Context, f PointFilter) ([]PointSummary, int, error)
	GetStudentPoint(ctx context.Context, id uuid.UUID) (PointDetail, uuid.UUID, []uuid.UUID, error)
	ListExamplesByPointID(ctx context.Context, pointID uuid.UUID) ([]GrammarExample, error)
	ListRelatedPoints(ctx context.Context, ids []uuid.UUID, publishedOnly bool) ([]RelatedPointSummary, error)
	ResolvePublishedTopicForSRS(ctx context.Context, topicID uuid.UUID) (ResolvedTopic, error)

	// Admin topic queries
	ListAdminTopicsPaginated(ctx context.Context, f TopicFilter) ([]AdminTopic, int, error)
	GetAdminTopic(ctx context.Context, id uuid.UUID) (AdminTopic, error)
	CreateTopic(ctx context.Context, id, levelID uuid.UUID, in TopicInput) error
	LockTopicVersion(ctx context.Context, id uuid.UUID) (int, error)
	UpdateTopic(ctx context.Context, id, levelID uuid.UUID, in TopicInput) error
	DeleteTopic(ctx context.Context, id uuid.UUID) error

	// Admin point queries
	ListAdminPointsPaginated(ctx context.Context, f PointFilter) ([]AdminPointSummary, int, error)
	GetAdminPoint(ctx context.Context, id uuid.UUID) (AdminPointDetail, error)
	GetTopicLevelID(ctx context.Context, topicID uuid.UUID) (uuid.UUID, error)
	CountExistingPoints(ctx context.Context, ids []uuid.UUID) (int, error)
	CreatePointAndExamples(ctx context.Context, id, levelID uuid.UUID, in PointInput) error
	LockPointVersion(ctx context.Context, id uuid.UUID) (int, error)
	UpdatePointAndExamples(ctx context.Context, id, levelID uuid.UUID, in PointInput) error
	DeletePoint(ctx context.Context, id uuid.UUID) error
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

func parseFormula(raw []byte) ([]string, error) {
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

func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

func (r *dbRepository) ListStudentTopics(ctx context.Context, f TopicFilter) ([]TopicSummary, error) {
	rows, err := r.q.Query(ctx, `
		WITH jlpt(code, ord) AS (
			VALUES ('N5', 1), ('N4', 2), ('N3', 3), ('N2', 4), ('N1', 5)
		)
		SELECT
			t.id,
			t.title,
			t.description,
			l.code,
			t.level_id,
			t.order_index,
			(SELECT COUNT(*)::int FROM grammar_points gp WHERE gp.topic_id = t.id AND gp.is_published = true)
		FROM grammar_topics t
		JOIN levels l ON l.id = t.level_id
		LEFT JOIN jlpt j ON j.code = l.code
		WHERE t.is_published = true
		  AND l.is_active = true
		  AND ($1 = '' OR l.code = $1)
		  AND ($2 = '' OR strpos(lower(t.title || ' ' || t.description), lower($2)) > 0)
		ORDER BY COALESCE(j.ord, 999) ASC, t.order_index ASC, t.id ASC
	`, f.Level, f.Search)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]TopicSummary, 0)
	for rows.Next() {
		var item TopicSummary
		if err := rows.Scan(&item.ID, &item.Title, &item.Description, &item.Level, &item.levelID, &item.OrderIndex, &item.PointCount); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *dbRepository) GetStudentTopic(ctx context.Context, id uuid.UUID) (TopicDetail, uuid.UUID, error) {
	var detail TopicDetail
	var levelID uuid.UUID
	err := r.q.QueryRow(ctx, `
		SELECT
			t.id,
			t.title,
			t.description,
			l.code,
			t.level_id,
			t.order_index,
			t.created_at,
			t.updated_at
		FROM grammar_topics t
		JOIN levels l ON l.id = t.level_id
		WHERE t.id = $1 AND t.is_published = true AND l.is_active = true
	`, id).Scan(
		&detail.ID,
		&detail.Title,
		&detail.Description,
		&detail.Level,
		&levelID,
		&detail.OrderIndex,
		&detail.CreatedAt,
		&detail.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return TopicDetail{}, uuid.Nil, ErrTopicNotFound
		}
		return TopicDetail{}, uuid.Nil, err
	}

	rows, err := r.q.Query(ctx, `
		SELECT
			gp.id,
			gp.topic_id,
			t.title,
			l.code,
			gp.pattern,
			gp.meaning_short,
			gp.formula,
			gp.order_index,
			(SELECT COUNT(*)::int FROM grammar_examples ge WHERE ge.grammar_point_id = gp.id)
		FROM grammar_points gp
		JOIN grammar_topics t ON t.id = gp.topic_id
		JOIN levels l ON l.id = gp.level_id
		WHERE gp.topic_id = $1 AND gp.is_published = true
		ORDER BY gp.order_index ASC, gp.id ASC
	`, id)
	if err != nil {
		return TopicDetail{}, uuid.Nil, err
	}
	defer rows.Close()

	points := make([]PointSummary, 0)
	for rows.Next() {
		var p PointSummary
		var formulaRaw []byte
		if err := rows.Scan(&p.ID, &p.TopicID, &p.TopicTitle, &p.Level, &p.Pattern, &p.MeaningShort, &formulaRaw, &p.OrderIndex, &p.ExampleCount); err != nil {
			return TopicDetail{}, uuid.Nil, err
		}
		formula, err := parseFormula(formulaRaw)
		if err != nil {
			return TopicDetail{}, uuid.Nil, err
		}
		p.Formula = formula
		points = append(points, p)
	}
	if err := rows.Err(); err != nil {
		return TopicDetail{}, uuid.Nil, err
	}

	detail.Points = points
	detail.PointCount = len(points)
	return detail, levelID, nil
}

func (r *dbRepository) ListTopicSRSStats(ctx context.Context, userID uuid.UUID, topicIDs []uuid.UUID, dayEndUTC time.Time) (map[uuid.UUID]TopicSRSStats, error) {
	stats := make(map[uuid.UUID]TopicSRSStats, len(topicIDs))
	if len(topicIDs) == 0 {
		return stats, nil
	}
	ids := uuidStrings(topicIDs)

	enrollRows, err := r.q.Query(ctx, `
		SELECT source_id, enrolled_at
		FROM srs_enrollments
		WHERE user_id = $1
		  AND source_type = 'grammar_topic'
		  AND source_id = ANY($2::uuid[])
	`, userID, ids)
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
		stats[sourceID] = TopicSRSStats{
			TopicID:    sourceID,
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
			COUNT(*) FILTER (WHERE gp.is_published AND gt.is_published AND gl.is_active AND c.introduced_at IS NOT NULL AND c.due_at < $3)::int AS due_cards
		FROM srs_cards c
		JOIN grammar_points gp ON gp.id = c.item_id
		JOIN grammar_topics gt ON gt.id = gp.topic_id
		JOIN levels gl ON gl.id = gp.level_id
		WHERE c.user_id = $1
		  AND c.item_type = 'grammar'
		  AND c.source_type = 'grammar_topic'
		  AND c.source_id = ANY($2::uuid[])
		GROUP BY c.source_id
	`, userID, ids, dayEndUTC, MasteryStabilityDays)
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
		st.TopicID = sourceID
		st.TotalCards = total
		st.NewCards = newC
		st.LearningCards = learning
		st.ReviewCards = review
		st.MasteredCards = mastered
		st.DueCards = due
		stats[sourceID] = st
	}
	return stats, cardRows.Err()
}

func (r *dbRepository) ListStudentPointsPaginated(ctx context.Context, f PointFilter) ([]PointSummary, int, error) {
	const fromWhere = `
		FROM grammar_points gp
		JOIN grammar_topics gt ON gt.id = gp.topic_id
		JOIN levels l ON l.id = gp.level_id
		WHERE gp.is_published = true
		  AND ($4::uuid[] IS NULL OR gp.id=ANY($4::uuid[]))
		  AND gt.is_published = true
		  AND l.is_active = true
		  AND ($1 = '' OR l.code = $1)
		  AND ($2::uuid IS NULL OR gp.topic_id = $2)
		  AND ($3 = '' OR strpos(lower(gp.pattern || ' ' || gp.meaning_short || ' ' || gt.title), lower($3)) > 0)
	`
	const selectCols = `
		SELECT
			gp.id,
			gp.topic_id,
			gt.title,
			l.code,
			gp.pattern,
			gp.meaning_short,
			gp.formula,
			gp.order_index,
			(SELECT COUNT(*)::int FROM grammar_examples ge WHERE ge.grammar_point_id = gp.id),
			COUNT(*) OVER()::int
	`
	const orderBy = ` ORDER BY l.order_index ASC, gt.order_index ASC, gp.order_index ASC, gp.id ASC`

	var (
		rows pgx.Rows
		err  error
	)
	if f.Pagination.Paginated {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy+` LIMIT $5 OFFSET $6`, f.Level, f.TopicID, f.Search, learningaccess.From(ctx).IDs("grammar"), f.Pagination.Limit, f.Pagination.Offset())
	} else {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy, f.Level, f.TopicID, f.Search, learningaccess.From(ctx).IDs("grammar"))
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]PointSummary, 0)
	var total int
	for rows.Next() {
		var p PointSummary
		var formulaRaw []byte
		if err := rows.Scan(&p.ID, &p.TopicID, &p.TopicTitle, &p.Level, &p.Pattern, &p.MeaningShort, &formulaRaw, &p.OrderIndex, &p.ExampleCount, &total); err != nil {
			return nil, 0, err
		}
		formula, err := parseFormula(formulaRaw)
		if err != nil {
			return nil, 0, err
		}
		p.Formula = formula
		items = append(items, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	if len(items) == 0 && f.Pagination.Paginated && f.Pagination.Offset() > 0 {
		if err := r.q.QueryRow(ctx, `SELECT COUNT(*)::int `+fromWhere, f.Level, f.TopicID, f.Search).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	return items, total, nil
}

func (r *dbRepository) GetStudentPoint(ctx context.Context, id uuid.UUID) (PointDetail, uuid.UUID, []uuid.UUID, error) {
	var detail PointDetail
	var levelID uuid.UUID
	var formulaRaw []byte
	var relatedIDs []uuid.UUID

	err := r.q.QueryRow(ctx, `
		SELECT
			gp.id,
			gp.topic_id,
			gt.title,
			l.code,
			gp.level_id,
			gp.pattern,
			gp.meaning_short,
			gp.formula,
			gp.explanation_html,
			gp.notes_html,
			gp.related_point_ids,
			gp.order_index,
			gp.created_at,
			gp.updated_at
		FROM grammar_points gp
		JOIN grammar_topics gt ON gt.id = gp.topic_id
		JOIN levels l ON l.id = gp.level_id
		WHERE gp.id = $1 AND gp.is_published = true AND gt.is_published = true AND l.is_active = true
	`, id).Scan(
		&detail.ID,
		&detail.TopicID,
		&detail.TopicTitle,
		&detail.Level,
		&levelID,
		&detail.Pattern,
		&detail.MeaningShort,
		&formulaRaw,
		&detail.ExplanationHTML,
		&detail.NotesHTML,
		&relatedIDs,
		&detail.OrderIndex,
		&detail.CreatedAt,
		&detail.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PointDetail{}, uuid.Nil, nil, ErrPointNotFound
		}
		return PointDetail{}, uuid.Nil, nil, err
	}
	formula, err := parseFormula(formulaRaw)
	if err != nil {
		return PointDetail{}, uuid.Nil, nil, err
	}
	detail.Formula = formula
	detail.Examples = make([]GrammarExample, 0)
	detail.RelatedPoints = make([]RelatedPointSummary, 0)
	return detail, levelID, relatedIDs, nil
}

func (r *dbRepository) ListExamplesByPointID(ctx context.Context, pointID uuid.UUID) ([]GrammarExample, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id, japanese, furigana, indonesian, highlight_text, highlight_start, highlight_end, tokens, distractors, order_index
		FROM grammar_examples
		WHERE grammar_point_id = $1
		ORDER BY order_index ASC, id ASC
	`, pointID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	examples := make([]GrammarExample, 0)
	for rows.Next() {
		var ex GrammarExample
		var furiganaRaw []byte
		if err := rows.Scan(
			&ex.ID,
			&ex.Japanese,
			&furiganaRaw,
			&ex.Indonesian,
			&ex.HighlightText,
			&ex.HighlightStart,
			&ex.HighlightEnd,
			&ex.Tokens,
			&ex.Distractors,
			&ex.OrderIndex,
		); err != nil {
			return nil, err
		}
		ex.Furigana = make([]Furigana, 0)
		if len(furiganaRaw) > 0 {
			if err := json.Unmarshal(furiganaRaw, &ex.Furigana); err != nil {
				return nil, err
			}
		}
		if ex.Tokens == nil {
			ex.Tokens = make([]string, 0)
		}
		if ex.Distractors == nil {
			ex.Distractors = make([]string, 0)
		}
		examples = append(examples, ex)
	}
	return examples, rows.Err()
}

func (r *dbRepository) ListRelatedPoints(ctx context.Context, ids []uuid.UUID, publishedOnly bool) ([]RelatedPointSummary, error) {
	result := make([]RelatedPointSummary, 0)
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := r.q.Query(ctx, `
		SELECT gp.id, gp.topic_id, l.code, gp.pattern, gp.meaning_short
		FROM grammar_points gp
		JOIN grammar_topics gt ON gt.id = gp.topic_id
		JOIN levels l ON l.id = gp.level_id
		WHERE gp.id = ANY($1::uuid[])
		  AND ($2 = false OR (gp.is_published = true AND gt.is_published = true AND l.is_active = true))
		ORDER BY l.order_index ASC, gp.order_index ASC, gp.id ASC
	`, uuidStrings(ids), publishedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var item RelatedPointSummary
		if err := rows.Scan(&item.ID, &item.TopicID, &item.Level, &item.Pattern, &item.MeaningShort); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (r *dbRepository) ResolvePublishedTopicForSRS(ctx context.Context, topicID uuid.UUID) (ResolvedTopic, error) {
	var res ResolvedTopic
	err := r.q.QueryRow(ctx, `
		SELECT t.id, t.level_id, l.code
		FROM grammar_topics t
		JOIN levels l ON l.id = t.level_id
		WHERE t.id = $1 AND t.is_published = true AND l.is_active = true
	`, topicID).Scan(&res.TopicID, &res.LevelID, &res.LevelCode)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ResolvedTopic{}, ErrTopicNotFound
		}
		return ResolvedTopic{}, err
	}

	rows, err := r.q.Query(ctx, `
		SELECT id
		FROM grammar_points
		WHERE topic_id = $1 AND is_published = true
		ORDER BY order_index ASC, id ASC
	`, topicID)
	if err != nil {
		return ResolvedTopic{}, err
	}
	defer rows.Close()

	res.PointIDs = make([]uuid.UUID, 0)
	for rows.Next() {
		var pid uuid.UUID
		if err := rows.Scan(&pid); err != nil {
			return ResolvedTopic{}, err
		}
		res.PointIDs = append(res.PointIDs, pid)
	}
	return res, rows.Err()
}

func (r *dbRepository) ListAdminTopicsPaginated(ctx context.Context, f TopicFilter) ([]AdminTopic, int, error) {
	const fromWhere = `
		FROM grammar_topics t
		JOIN levels l ON l.id = t.level_id
		WHERE ($1 = '' OR l.code = $1)
		  AND (
			$2 = '' OR $2 = 'all'
			OR ($2 = 'published' AND t.is_published = true)
			OR ($2 = 'draft' AND t.is_published = false)
		  )
		  AND ($3 = '' OR strpos(lower(t.title || ' ' || t.description), lower($3)) > 0)
	`
	const selectCols = `
		SELECT
			t.id,
			t.title,
			t.description,
			l.code,
			t.level_id,
			t.order_index,
			t.is_published,
			t.version,
			(SELECT COUNT(*)::int FROM grammar_points gp WHERE gp.topic_id = t.id),
			t.created_at,
			t.updated_at,
			COUNT(*) OVER()::int
	`
	const orderBy = ` ORDER BY l.order_index ASC, t.order_index ASC, t.id ASC`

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

	items := make([]AdminTopic, 0)
	var total int
	for rows.Next() {
		var item AdminTopic
		if err := rows.Scan(
			&item.ID, &item.Title, &item.Description, &item.Level, &item.LevelID,
			&item.OrderIndex, &item.IsPublished, &item.Version, &item.PointCount,
			&item.CreatedAt, &item.UpdatedAt, &total,
		); err != nil {
			return nil, 0, err
		}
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

func (r *dbRepository) GetAdminTopic(ctx context.Context, id uuid.UUID) (AdminTopic, error) {
	var item AdminTopic
	err := r.q.QueryRow(ctx, `
		SELECT
			t.id,
			t.title,
			t.description,
			l.code,
			t.level_id,
			t.order_index,
			t.is_published,
			t.version,
			(SELECT COUNT(*)::int FROM grammar_points gp WHERE gp.topic_id = t.id),
			t.created_at,
			t.updated_at
		FROM grammar_topics t
		JOIN levels l ON l.id = t.level_id
		WHERE t.id = $1
	`, id).Scan(
		&item.ID, &item.Title, &item.Description, &item.Level, &item.LevelID,
		&item.OrderIndex, &item.IsPublished, &item.Version, &item.PointCount,
		&item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AdminTopic{}, ErrTopicNotFound
		}
		return AdminTopic{}, err
	}
	return item, nil
}

func (r *dbRepository) CreateTopic(ctx context.Context, id, levelID uuid.UUID, in TopicInput) error {
	_, err := r.q.Exec(ctx, `
		INSERT INTO grammar_topics (id, title, description, level_id, order_index, is_published)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, id, in.Title, in.Description, levelID, in.OrderIndex, in.IsPublished)
	return err
}

func (r *dbRepository) LockTopicVersion(ctx context.Context, id uuid.UUID) (int, error) {
	var version int
	err := r.q.QueryRow(ctx, `SELECT version FROM grammar_topics WHERE id = $1 FOR UPDATE`, id).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrTopicNotFound
		}
		return 0, err
	}
	return version, nil
}

func (r *dbRepository) UpdateTopic(ctx context.Context, id, levelID uuid.UUID, in TopicInput) error {
	tag, err := r.q.Exec(ctx, `
		UPDATE grammar_topics
		SET title = $2,
		    description = $3,
		    level_id = $4,
		    order_index = $5,
		    is_published = $6,
		    version = version + 1,
		    updated_at = now()
		WHERE id = $1 AND version = $7
	`, id, in.Title, in.Description, levelID, in.OrderIndex, in.IsPublished, in.Version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (r *dbRepository) DeleteTopic(ctx context.Context, id uuid.UUID) error {
	tag, err := r.q.Exec(ctx, `DELETE FROM grammar_topics WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrTopicNotFound
	}
	return nil
}

func (r *dbRepository) ListAdminPointsPaginated(ctx context.Context, f PointFilter) ([]AdminPointSummary, int, error) {
	const fromWhere = `
		FROM grammar_points gp
		JOIN grammar_topics gt ON gt.id = gp.topic_id
		JOIN levels l ON l.id = gp.level_id
		WHERE ($1 = '' OR l.code = $1)
		  AND ($2::uuid IS NULL OR gp.topic_id = $2)
		  AND (
			$3 = '' OR $3 = 'all'
			OR ($3 = 'published' AND gp.is_published = true)
			OR ($3 = 'draft' AND gp.is_published = false)
		  )
		  AND ($4 = '' OR strpos(lower(gp.pattern || ' ' || gp.meaning_short || ' ' || gt.title), lower($4)) > 0)
	`
	const selectCols = `
		SELECT
			gp.id,
			gp.topic_id,
			gt.title,
			l.code,
			gp.level_id,
			gp.pattern,
			gp.meaning_short,
			gp.formula,
			gp.order_index,
			gp.is_published,
			gp.version,
			(SELECT COUNT(*)::int FROM grammar_examples ge WHERE ge.grammar_point_id = gp.id),
			gp.created_at,
			gp.updated_at,
			COUNT(*) OVER()::int
	`
	const orderBy = ` ORDER BY l.order_index ASC, gt.order_index ASC, gp.order_index ASC, gp.id ASC`

	var (
		rows pgx.Rows
		err  error
	)
	if f.Pagination.Paginated {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy+` LIMIT $5 OFFSET $6`, f.Level, f.TopicID, f.Status, f.Search, f.Pagination.Limit, f.Pagination.Offset())
	} else {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy, f.Level, f.TopicID, f.Status, f.Search)
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]AdminPointSummary, 0)
	var total int
	for rows.Next() {
		var p AdminPointSummary
		var formulaRaw []byte
		if err := rows.Scan(
			&p.ID, &p.TopicID, &p.TopicTitle, &p.Level, &p.LevelID,
			&p.Pattern, &p.MeaningShort, &formulaRaw, &p.OrderIndex,
			&p.IsPublished, &p.Version, &p.ExampleCount,
			&p.CreatedAt, &p.UpdatedAt, &total,
		); err != nil {
			return nil, 0, err
		}
		formula, err := parseFormula(formulaRaw)
		if err != nil {
			return nil, 0, err
		}
		p.Formula = formula
		items = append(items, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(items) == 0 && f.Pagination.Paginated && f.Pagination.Offset() > 0 {
		if err := r.q.QueryRow(ctx, `SELECT COUNT(*)::int `+fromWhere, f.Level, f.TopicID, f.Status, f.Search).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	return items, total, nil
}

func (r *dbRepository) GetAdminPoint(ctx context.Context, id uuid.UUID) (AdminPointDetail, error) {
	var p AdminPointDetail
	var formulaRaw []byte
	err := r.q.QueryRow(ctx, `
		SELECT
			gp.id,
			gp.topic_id,
			gt.title,
			l.code,
			gp.level_id,
			gp.pattern,
			gp.meaning_short,
			gp.formula,
			gp.explanation_html,
			gp.notes_html,
			gp.related_point_ids,
			gp.order_index,
			gp.is_published,
			gp.version,
			gp.created_at,
			gp.updated_at
		FROM grammar_points gp
		JOIN grammar_topics gt ON gt.id = gp.topic_id
		JOIN levels l ON l.id = gp.level_id
		WHERE gp.id = $1
	`, id).Scan(
		&p.ID, &p.TopicID, &p.TopicTitle, &p.Level, &p.LevelID,
		&p.Pattern, &p.MeaningShort, &formulaRaw,
		&p.ExplanationHTML, &p.NotesHTML, &p.RelatedPointIDs,
		&p.OrderIndex, &p.IsPublished, &p.Version,
		&p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AdminPointDetail{}, ErrPointNotFound
		}
		return AdminPointDetail{}, err
	}
	formula, err := parseFormula(formulaRaw)
	if err != nil {
		return AdminPointDetail{}, err
	}
	p.Formula = formula
	if p.RelatedPointIDs == nil {
		p.RelatedPointIDs = make([]uuid.UUID, 0)
	}
	p.RelatedPoints = make([]RelatedPointSummary, 0)
	p.Examples = make([]GrammarExample, 0)
	return p, nil
}

func (r *dbRepository) GetTopicLevelID(ctx context.Context, topicID uuid.UUID) (uuid.UUID, error) {
	var levelID uuid.UUID
	err := r.q.QueryRow(ctx, `SELECT level_id FROM grammar_topics WHERE id = $1`, topicID).Scan(&levelID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, FieldErrors{"topic_id": "Topik tata bahasa tidak ditemukan."}
		}
		return uuid.Nil, err
	}
	return levelID, nil
}

func (r *dbRepository) CountExistingPoints(ctx context.Context, ids []uuid.UUID) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var count int
	err := r.q.QueryRow(ctx, `SELECT COUNT(*)::int FROM grammar_points WHERE id = ANY($1::uuid[])`, uuidStrings(ids)).Scan(&count)
	return count, err
}

func (r *dbRepository) insertExamples(ctx context.Context, pointID uuid.UUID, examples []ExampleInput) error {
	for i, ex := range examples {
		furiganaRaw, err := json.Marshal(ex.Furigana)
		if err != nil {
			return err
		}
		orderIdx := ex.OrderIndex
		if orderIdx <= 0 {
			orderIdx = i + 1
		}
		if _, err := r.q.Exec(ctx, `
			INSERT INTO grammar_examples (
				id, grammar_point_id, japanese, furigana, indonesian,
				highlight_text, highlight_start, highlight_end,
				tokens, distractors, order_index
			) VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7, $8, $9, $10, $11)
		`,
			uuid.New(),
			pointID,
			ex.Japanese,
			string(furiganaRaw),
			ex.Indonesian,
			ex.HighlightText,
			ex.HighlightStart,
			ex.HighlightEnd,
			ex.Tokens,
			ex.Distractors,
			orderIdx,
		); err != nil {
			return err
		}
	}
	return nil
}

func (r *dbRepository) CreatePointAndExamples(ctx context.Context, id, levelID uuid.UUID, in PointInput) error {
	formulaRaw, err := json.Marshal(in.Formula)
	if err != nil {
		return err
	}
	if _, err := r.q.Exec(ctx, `
		INSERT INTO grammar_points (
			id, topic_id, level_id, pattern, meaning_short, formula,
			explanation_html, notes_html, related_point_ids, order_index, is_published
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9::uuid[], $10, $11)
	`,
		id,
		in.TopicID,
		levelID,
		in.Pattern,
		in.MeaningShort,
		string(formulaRaw),
		in.ExplanationHTML,
		in.NotesHTML,
		uuidStrings(in.RelatedPointIDs),
		in.OrderIndex,
		in.IsPublished,
	); err != nil {
		return err
	}
	return r.insertExamples(ctx, id, in.Examples)
}

func (r *dbRepository) LockPointVersion(ctx context.Context, id uuid.UUID) (int, error) {
	var version int
	err := r.q.QueryRow(ctx, `SELECT version FROM grammar_points WHERE id = $1 FOR UPDATE`, id).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrPointNotFound
		}
		return 0, err
	}
	return version, nil
}

func (r *dbRepository) UpdatePointAndExamples(ctx context.Context, id, levelID uuid.UUID, in PointInput) error {
	formulaRaw, err := json.Marshal(in.Formula)
	if err != nil {
		return err
	}
	tag, err := r.q.Exec(ctx, `
		UPDATE grammar_points
		SET topic_id = $2,
		    level_id = $3,
		    pattern = $4,
		    meaning_short = $5,
		    formula = $6::jsonb,
		    explanation_html = $7,
		    notes_html = $8,
		    related_point_ids = $9::uuid[],
		    order_index = $10,
		    is_published = $11,
		    version = version + 1,
		    updated_at = now()
		WHERE id = $1 AND version = $12
	`,
		id,
		in.TopicID,
		levelID,
		in.Pattern,
		in.MeaningShort,
		string(formulaRaw),
		in.ExplanationHTML,
		in.NotesHTML,
		uuidStrings(in.RelatedPointIDs),
		in.OrderIndex,
		in.IsPublished,
		in.Version,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}

	if _, err := r.q.Exec(ctx, `DELETE FROM grammar_examples WHERE grammar_point_id = $1`, id); err != nil {
		return err
	}
	return r.insertExamples(ctx, id, in.Examples)
}

func (r *dbRepository) DeletePoint(ctx context.Context, id uuid.UUID) error {
	tag, err := r.q.Exec(ctx, `DELETE FROM grammar_points WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrPointNotFound
	}
	return nil
}
