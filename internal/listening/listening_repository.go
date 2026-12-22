package listening

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	InsertMedia(ctx context.Context, m Media) error
	GetMediaMap(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]MediaRef, error)

	// Student queries
	ListStudentSetsPaginated(ctx context.Context, userID uuid.UUID, localDay time.Time, f SetFilter) ([]StudentSetSummary, int, error)
	GetStudentSetOverview(ctx context.Context, userID uuid.UUID, localDay time.Time, id uuid.UUID) (StudentSetOverview, uuid.UUID, error)
	ListItemsBySetID(ctx context.Context, setID uuid.UUID) ([]StoredItem, error)
	CreateAttempt(ctx context.Context, id, userID, setID uuid.UUID, mode AttemptMode, totalItems int, startedAt time.Time) error
	GetAttempt(ctx context.Context, attemptID, userID uuid.UUID) (AttemptRow, error)
	LockAttemptForUpdate(ctx context.Context, attemptID, userID uuid.UUID) (AttemptRow, error)
	UpsertAnswer(ctx context.Context, attemptID, itemID uuid.UUID, selectedIndex int16, isCorrect bool) error
	ListAnswersByAttemptID(ctx context.Context, attemptID uuid.UUID) ([]AnswerRow, error)
	FinalizeAttempt(ctx context.Context, attemptID uuid.UUID, correctCount int, scorePercent float64, submittedAt time.Time) error

	// Admin queries
	ListAdminSetsPaginated(ctx context.Context, f SetFilter) ([]AdminSetSummary, int, error)
	GetAdminSetSummary(ctx context.Context, id uuid.UUID) (AdminSetSummary, error)
	LockSetVersion(ctx context.Context, id uuid.UUID) (int, error)
	CreateSetAndItems(ctx context.Context, id, levelID uuid.UUID, in SetInput, items []StoredItem) error
	UpdateSetAndItems(ctx context.Context, id, levelID uuid.UUID, in SetInput, items []StoredItem) error
	UpdateItemAudio(ctx context.Context, itemID uuid.UUID, scriptHash string, audioMediaID *uuid.UUID, options []StoredOption) error
	DeleteSet(ctx context.Context, id uuid.UUID) error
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

func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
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

func (r *dbRepository) InsertMedia(ctx context.Context, m Media) error {
	var uploadedBy *uuid.UUID
	if m.UploadedBy != uuid.Nil {
		u := m.UploadedBy
		uploadedBy = &u
	}
	status := m.Status
	if status == "" {
		status = "ready"
	}
	_, err := r.q.Exec(ctx, `
		INSERT INTO listening_media (id, kind, bucket, object_path, mime_type, size_bytes, uploaded_by, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, m.ID, m.Kind, m.Bucket, m.ObjectPath, m.MIMEType, m.SizeBytes, uploadedBy, status)
	return err
}

func (r *dbRepository) GetMediaMap(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]MediaRef, error) {
	out := make(map[uuid.UUID]MediaRef, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.q.Query(ctx, `
		SELECT id, kind, bucket, object_path
		FROM listening_media
		WHERE id = ANY($1::uuid[]) AND status = 'ready'
	`, uuidStrings(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var m MediaRef
		if err := rows.Scan(&m.ID, &m.Kind, &m.Bucket, &m.ObjectPath); err != nil {
			return nil, err
		}
		out[m.ID] = m
	}
	return out, rows.Err()
}

func (r *dbRepository) ListStudentSetsPaginated(ctx context.Context, userID uuid.UUID, localDay time.Time, f SetFilter) ([]StudentSetSummary, int, error) {
	dayStr := localDay.UTC().Format("2006-01-02")
	const fromWhere = `
		FROM listening_sets s
		JOIN levels l ON l.id = s.level_id
		WHERE s.is_published = true
		  AND ($6::uuid[] IS NULL OR s.id=ANY($6::uuid[]))
		  AND l.is_active = true
		  AND ($1 = '' OR l.code = $1)
		  AND ($2 = '' OR s.item_type::text = $2)
		  AND ($3 = '' OR strpos(lower(s.title || ' ' || s.description), lower($3)) > 0)
	`
	const selectCols = `
		SELECT
			s.id,
			s.title,
			s.description,
			l.code,
			s.level_id,
			s.item_type::text,
			s.order_index,
			(SELECT COUNT(*)::int FROM listening_items li WHERE li.set_id = s.id),
			(SELECT MAX(la.score_percent)::double precision FROM listening_attempts la WHERE la.user_id = $4 AND la.set_id = s.id AND la.submitted_at IS NOT NULL),
			(SELECT COUNT(*)::int FROM listening_attempts la WHERE la.user_id = $4 AND la.set_id = s.id AND la.submitted_at IS NOT NULL),
			EXISTS (
				SELECT 1 FROM activity_events ae
				WHERE ae.user_id = $4 AND ae.kind = 'listening_attempt' AND ae.ref_id = s.id AND ae.local_day = $5::date
			),
			COUNT(*) OVER()::int
	`
	const orderBy = ` ORDER BY l.order_index ASC, s.order_index ASC, s.id ASC`

	var (
		rows pgx.Rows
		err  error
	)
	if f.Pagination.Paginated {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy+` LIMIT $7 OFFSET $8`, f.Level, f.Type, f.Search, userID, dayStr, learningaccess.From(ctx).IDs("listening"), f.Pagination.Limit, f.Pagination.Offset())
	} else {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy, f.Level, f.Type, f.Search, userID, dayStr, learningaccess.From(ctx).IDs("listening"))
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]StudentSetSummary, 0)
	var total int
	for rows.Next() {
		var s StudentSetSummary
		var typeRaw string
		if err := rows.Scan(
			&s.ID, &s.Title, &s.Description, &s.Level, &s.levelID, &typeRaw, &s.OrderIndex,
			&s.ItemCount, &s.BestScore, &s.AttemptsCount, &s.CompletedToday, &total,
		); err != nil {
			return nil, 0, err
		}
		s.ItemType = ItemType(typeRaw)
		items = append(items, s)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(items) == 0 && f.Pagination.Paginated && f.Pagination.Offset() > 0 {
		if err := r.q.QueryRow(ctx, `SELECT COUNT(*)::int `+fromWhere, f.Level, f.Type, f.Search).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	return items, total, nil
}

func (r *dbRepository) GetStudentSetOverview(ctx context.Context, userID uuid.UUID, localDay time.Time, id uuid.UUID) (StudentSetOverview, uuid.UUID, error) {
	dayStr := localDay.UTC().Format("2006-01-02")
	var ov StudentSetOverview
	var levelID uuid.UUID
	var typeRaw string

	err := r.q.QueryRow(ctx, `
		SELECT
			s.id,
			s.title,
			s.description,
			l.code,
			s.level_id,
			s.item_type::text,
			s.order_index,
			(SELECT COUNT(*)::int FROM listening_items li WHERE li.set_id = s.id),
			(SELECT MAX(la.score_percent)::double precision FROM listening_attempts la WHERE la.user_id = $1 AND la.set_id = s.id AND la.submitted_at IS NOT NULL),
			(SELECT COUNT(*)::int FROM listening_attempts la WHERE la.user_id = $1 AND la.set_id = s.id AND la.submitted_at IS NOT NULL),
			EXISTS (
				SELECT 1 FROM activity_events ae
				WHERE ae.user_id = $1 AND ae.kind = 'listening_attempt' AND ae.ref_id = s.id AND ae.local_day = $2::date
			),
			s.created_at,
			s.updated_at
		FROM listening_sets s
		JOIN levels l ON l.id = s.level_id
		WHERE s.id = $3 AND s.is_published = true AND l.is_active = true
	`, userID, dayStr, id).Scan(
		&ov.ID, &ov.Title, &ov.Description, &ov.Level, &levelID, &typeRaw, &ov.OrderIndex,
		&ov.ItemCount, &ov.BestScore, &ov.AttemptsCount, &ov.CompletedToday,
		&ov.CreatedAt, &ov.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StudentSetOverview{}, uuid.Nil, ErrSetNotFound
		}
		return StudentSetOverview{}, uuid.Nil, err
	}
	ov.ItemType = ItemType(typeRaw)
	ov.levelID = levelID
	return ov, levelID, nil
}

func (r *dbRepository) ListItemsBySetID(ctx context.Context, setID uuid.UUID) ([]StoredItem, error) {
	rows, err := r.q.Query(ctx, `
		SELECT
			id,
			item_type::text,
			order_index,
			prompt_text,
			question_position,
			script,
			script_hash,
			audio_media_id,
			situation_image_media_id,
			options,
			correct_index,
			explanation_html,
			created_at,
			updated_at
		FROM listening_items
		WHERE set_id = $1
		ORDER BY order_index ASC, id ASC
	`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]StoredItem, 0)
	for rows.Next() {
		var item StoredItem
		var typeRaw string
		var scriptRaw, optionsRaw []byte
		if err := rows.Scan(
			&item.ID, &typeRaw, &item.OrderIndex, &item.PromptText, &item.QuestionPosition,
			&scriptRaw, &item.ScriptHash, &item.AudioMediaID, &item.SituationImageMediaID,
			&optionsRaw, &item.CorrectIndex, &item.ExplanationHTML, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.ItemType = ItemType(typeRaw)
		item.Script = make([]ScriptTurn, 0)
		if len(scriptRaw) > 0 {
			if err := json.Unmarshal(scriptRaw, &item.Script); err != nil {
				return nil, err
			}
		}
		item.Options = make([]StoredOption, 0)
		if len(optionsRaw) > 0 {
			if err := json.Unmarshal(optionsRaw, &item.Options); err != nil {
				return nil, err
			}
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *dbRepository) CreateAttempt(ctx context.Context, id, userID, setID uuid.UUID, mode AttemptMode, totalItems int, startedAt time.Time) error {
	_, err := r.q.Exec(ctx, `
		INSERT INTO listening_attempts (id, user_id, set_id, mode, total_items, started_at)
		VALUES ($1, $2, $3, $4::listening_attempt_mode, $5, $6)
	`, id, userID, setID, string(mode), totalItems, startedAt)
	return err
}

func (r *dbRepository) scanAttempt(ctx context.Context, attemptID, userID uuid.UUID, lock bool) (AttemptRow, error) {
	query := `
		SELECT
			a.id,
			a.user_id,
			a.set_id,
			s.level_id,
			s.title,
			l.code,
			s.item_type::text,
			a.mode::text,
			a.total_items,
			a.correct_count,
			a.score_percent::double precision,
			a.started_at,
			a.submitted_at
		FROM listening_attempts a
		JOIN listening_sets s ON s.id = a.set_id
		JOIN levels l ON l.id = s.level_id
		WHERE a.id = $1 AND a.user_id = $2 AND l.is_active = true
	`
	if lock {
		query += ` FOR UPDATE OF a`
	}
	var row AttemptRow
	var itemTypeRaw, modeRaw string
	err := r.q.QueryRow(ctx, query, attemptID, userID).Scan(
		&row.ID, &row.UserID, &row.SetID, &row.LevelID, &row.SetTitle, &row.SetLevel,
		&itemTypeRaw, &modeRaw, &row.TotalItems, &row.CorrectCount,
		&row.ScorePercent, &row.StartedAt, &row.SubmittedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AttemptRow{}, ErrAttemptNotFound
		}
		return AttemptRow{}, err
	}
	row.SetItemType = ItemType(itemTypeRaw)
	row.Mode = AttemptMode(modeRaw)
	return row, nil
}

func (r *dbRepository) GetAttempt(ctx context.Context, attemptID, userID uuid.UUID) (AttemptRow, error) {
	return r.scanAttempt(ctx, attemptID, userID, false)
}

func (r *dbRepository) LockAttemptForUpdate(ctx context.Context, attemptID, userID uuid.UUID) (AttemptRow, error) {
	return r.scanAttempt(ctx, attemptID, userID, true)
}

func (r *dbRepository) UpsertAnswer(ctx context.Context, attemptID, itemID uuid.UUID, selectedIndex int16, isCorrect bool) error {
	_, err := r.q.Exec(ctx, `
		INSERT INTO listening_answers (id, attempt_id, item_id, selected_index, is_correct)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (attempt_id, item_id) DO UPDATE SET
			selected_index = EXCLUDED.selected_index,
			is_correct = EXCLUDED.is_correct,
			updated_at = now()
	`, uuid.New(), attemptID, itemID, selectedIndex, isCorrect)
	return err
}

func (r *dbRepository) ListAnswersByAttemptID(ctx context.Context, attemptID uuid.UUID) ([]AnswerRow, error) {
	rows, err := r.q.Query(ctx, `
		SELECT item_id, selected_index, is_correct
		FROM listening_answers
		WHERE attempt_id = $1
	`, attemptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AnswerRow, 0)
	for rows.Next() {
		var a AnswerRow
		if err := rows.Scan(&a.ItemID, &a.SelectedIndex, &a.IsCorrect); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *dbRepository) FinalizeAttempt(ctx context.Context, attemptID uuid.UUID, correctCount int, scorePercent float64, submittedAt time.Time) error {
	_, err := r.q.Exec(ctx, `
		UPDATE listening_attempts
		SET correct_count = $2,
		    score_percent = $3,
		    submitted_at = $4
		WHERE id = $1
	`, attemptID, correctCount, scorePercent, submittedAt)
	return err
}

func (r *dbRepository) ListAdminSetsPaginated(ctx context.Context, f SetFilter) ([]AdminSetSummary, int, error) {
	const fromWhere = `
		FROM listening_sets s
		JOIN levels l ON l.id = s.level_id
		WHERE ($1 = '' OR l.code = $1)
		  AND ($2 = '' OR s.item_type::text = $2)
		  AND (
			$3 = '' OR $3 = 'all'
			OR ($3 = 'published' AND s.is_published = true)
			OR ($3 = 'draft' AND s.is_published = false)
		  )
		  AND ($4 = '' OR strpos(lower(s.title || ' ' || s.description), lower($4)) > 0)
	`
	const selectCols = `
		SELECT
			s.id,
			s.title,
			s.description,
			l.code,
			s.level_id,
			s.item_type::text,
			s.order_index,
			(SELECT COUNT(*)::int FROM listening_items li WHERE li.set_id = s.id),
			s.is_published,
			s.version,
			s.created_at,
			s.updated_at,
			COUNT(*) OVER()::int
	`
	const orderBy = ` ORDER BY l.order_index ASC, s.order_index ASC, s.id ASC`

	var (
		rows pgx.Rows
		err  error
	)
	if f.Pagination.Paginated {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy+` LIMIT $5 OFFSET $6`, f.Level, f.Type, f.Status, f.Search, f.Pagination.Limit, f.Pagination.Offset())
	} else {
		rows, err = r.q.Query(ctx, selectCols+fromWhere+orderBy, f.Level, f.Type, f.Status, f.Search)
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]AdminSetSummary, 0)
	var total int
	for rows.Next() {
		var s AdminSetSummary
		var typeRaw string
		if err := rows.Scan(
			&s.ID, &s.Title, &s.Description, &s.Level, &s.LevelID, &typeRaw, &s.OrderIndex,
			&s.ItemCount, &s.IsPublished, &s.Version, &s.CreatedAt, &s.UpdatedAt, &total,
		); err != nil {
			return nil, 0, err
		}
		s.ItemType = ItemType(typeRaw)
		items = append(items, s)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(items) == 0 && f.Pagination.Paginated && f.Pagination.Offset() > 0 {
		if err := r.q.QueryRow(ctx, `SELECT COUNT(*)::int `+fromWhere, f.Level, f.Type, f.Status, f.Search).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	return items, total, nil
}

func (r *dbRepository) GetAdminSetSummary(ctx context.Context, id uuid.UUID) (AdminSetSummary, error) {
	var s AdminSetSummary
	var typeRaw string
	err := r.q.QueryRow(ctx, `
		SELECT
			s.id,
			s.title,
			s.description,
			l.code,
			s.level_id,
			s.item_type::text,
			s.order_index,
			(SELECT COUNT(*)::int FROM listening_items li WHERE li.set_id = s.id),
			s.is_published,
			s.version,
			s.created_at,
			s.updated_at
		FROM listening_sets s
		JOIN levels l ON l.id = s.level_id
		WHERE s.id = $1
	`, id).Scan(
		&s.ID, &s.Title, &s.Description, &s.Level, &s.LevelID, &typeRaw, &s.OrderIndex,
		&s.ItemCount, &s.IsPublished, &s.Version, &s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AdminSetSummary{}, ErrSetNotFound
		}
		return AdminSetSummary{}, err
	}
	s.ItemType = ItemType(typeRaw)
	return s, nil
}

func (r *dbRepository) LockSetVersion(ctx context.Context, id uuid.UUID) (int, error) {
	var version int
	err := r.q.QueryRow(ctx, `SELECT version FROM listening_sets WHERE id = $1 FOR UPDATE`, id).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrSetNotFound
		}
		return 0, err
	}
	return version, nil
}

func (r *dbRepository) insertItems(ctx context.Context, setID uuid.UUID, items []StoredItem) error {
	for i, item := range items {
		scriptRaw, err := json.Marshal(item.Script)
		if err != nil {
			return err
		}
		optionsRaw, err := json.Marshal(item.Options)
		if err != nil {
			return err
		}
		id := item.ID
		if id == uuid.Nil {
			id = uuid.New()
		}
		orderIdx := item.OrderIndex
		if orderIdx <= 0 {
			orderIdx = i + 1
		}
		if _, err := r.q.Exec(ctx, `
			INSERT INTO listening_items (
				id, set_id, item_type, order_index, prompt_text, question_position,
				script, script_hash, audio_media_id, situation_image_media_id,
				options, correct_index, explanation_html
			) VALUES ($1, $2, $3::listening_item_type, $4, $5, $6, $7::jsonb, $8, $9, $10, $11::jsonb, $12, $13)
		`,
			id, setID, string(item.ItemType), orderIdx, item.PromptText, item.QuestionPosition,
			string(scriptRaw), item.ScriptHash, item.AudioMediaID, item.SituationImageMediaID,
			string(optionsRaw), item.CorrectIndex, item.ExplanationHTML,
		); err != nil {
			return err
		}
	}
	return nil
}

func (r *dbRepository) CreateSetAndItems(ctx context.Context, id, levelID uuid.UUID, in SetInput, items []StoredItem) error {
	if _, err := r.q.Exec(ctx, `
		INSERT INTO listening_sets (id, title, description, level_id, item_type, order_index, is_published)
		VALUES ($1, $2, $3, $4, $5::listening_item_type, $6, $7)
	`, id, in.Title, in.Description, levelID, string(in.ItemType), in.OrderIndex, in.IsPublished); err != nil {
		return err
	}
	return r.insertItems(ctx, id, items)
}

func (r *dbRepository) UpdateSetAndItems(ctx context.Context, id, levelID uuid.UUID, in SetInput, items []StoredItem) error {
	tag, err := r.q.Exec(ctx, `
		UPDATE listening_sets
		SET title = $2,
		    description = $3,
		    level_id = $4,
		    item_type = $5::listening_item_type,
		    order_index = $6,
		    is_published = $7,
		    version = version + 1,
		    updated_at = now()
		WHERE id = $1 AND version = $8
	`, id, in.Title, in.Description, levelID, string(in.ItemType), in.OrderIndex, in.IsPublished, in.Version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}

	if len(items) == 0 {
		if _, err := r.q.Exec(ctx, `DELETE FROM listening_items WHERE set_id = $1`, id); err != nil {
			return err
		}
		return nil
	}

	keepIDs := make([]string, 0, len(items))
	for i := range items {
		if items[i].ID == uuid.Nil {
			items[i].ID = uuid.New()
		}
		keepIDs = append(keepIDs, items[i].ID.String())
	}
	if _, err := r.q.Exec(ctx, `
		DELETE FROM listening_items
		WHERE set_id = $1 AND NOT (id = ANY($2::uuid[]))
	`, id, keepIDs); err != nil {
		return err
	}

	for i, item := range items {
		scriptRaw, err := json.Marshal(item.Script)
		if err != nil {
			return err
		}
		optionsRaw, err := json.Marshal(item.Options)
		if err != nil {
			return err
		}
		orderIdx := item.OrderIndex
		if orderIdx <= 0 {
			orderIdx = i + 1
		}
		tag, err := r.q.Exec(ctx, `
			INSERT INTO listening_items (
				id, set_id, item_type, order_index, prompt_text, question_position,
				script, script_hash, audio_media_id, situation_image_media_id,
				options, correct_index, explanation_html
			) VALUES ($1, $2, $3::listening_item_type, $4, $5, $6, $7::jsonb, $8, $9, $10, $11::jsonb, $12, $13)
			ON CONFLICT (id) DO UPDATE SET
				item_type = EXCLUDED.item_type,
				order_index = EXCLUDED.order_index,
				prompt_text = EXCLUDED.prompt_text,
				question_position = EXCLUDED.question_position,
				script = EXCLUDED.script,
				script_hash = EXCLUDED.script_hash,
				audio_media_id = EXCLUDED.audio_media_id,
				situation_image_media_id = EXCLUDED.situation_image_media_id,
				options = EXCLUDED.options,
				correct_index = EXCLUDED.correct_index,
				explanation_html = EXCLUDED.explanation_html,
				updated_at = now()
			WHERE listening_items.set_id = EXCLUDED.set_id
		`,
			item.ID, id, string(item.ItemType), orderIdx, item.PromptText, item.QuestionPosition,
			string(scriptRaw), item.ScriptHash, item.AudioMediaID, item.SituationImageMediaID,
			string(optionsRaw), item.CorrectIndex, item.ExplanationHTML,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return FieldErrors{fmt.Sprintf("items.%d.id", i): "ID soal tidak ditemukan pada set choukai ini."}
		}
	}
	return nil
}

func (r *dbRepository) UpdateItemAudio(ctx context.Context, itemID uuid.UUID, scriptHash string, audioMediaID *uuid.UUID, options []StoredOption) error {
	optionsRaw, err := json.Marshal(options)
	if err != nil {
		return err
	}
	_, err = r.q.Exec(ctx, `
		UPDATE listening_items
		SET script_hash = $2,
		    audio_media_id = $3,
		    options = $4::jsonb,
		    updated_at = now()
		WHERE id = $1
	`, itemID, scriptHash, audioMediaID, string(optionsRaw))
	return err
}

func (r *dbRepository) DeleteSet(ctx context.Context, id uuid.UUID) error {
	tag, err := r.q.Exec(ctx, `DELETE FROM listening_sets WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrSetNotFound
	}
	return nil
}
