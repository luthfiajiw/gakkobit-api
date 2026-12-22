package jlpt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type StoredStimulusGroup struct {
	ID              uuid.UUID
	LevelID         uuid.UUID
	LevelCode       string
	Section         Section
	Title           string
	ContentHTML     string
	ImageMediaID    *uuid.UUID
	AudioMediaID    *uuid.UUID
	AudioScript     []listening.ScriptTurn
	AudioScriptHash string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type StoredQuestion struct {
	ID                   uuid.UUID
	LevelID              uuid.UUID
	LevelCode            string
	Section              Section
	MondaiType           MondaiType
	Usage                QuestionUsage
	StimulusGroupID      *uuid.UUID
	PromptText           string
	PromptHTML           string
	NarabekaeSlots       *NarabekaeSlots
	Options              []StoredOption
	CorrectIndex         int16
	ExplanationHTML      string
	PointsWeight         float64
	AudioMediaID         *uuid.UUID
	AudioScript          []listening.ScriptTurn
	AudioScriptHash      string
	AudioPauseSec        int
	ImageMediaID         *uuid.UUID
	GrammarPointID       *uuid.UUID
	KanjiID              *uuid.UUID
	KotobaID             *uuid.UUID
	IsActive             bool
	Version              int
	AssignedPackageID    *uuid.UUID
	AssignedPackageTitle string
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

type StoredPackage struct {
	ID           uuid.UUID
	LevelID      uuid.UUID
	LevelCode    string
	Code         string
	Title        string
	Description  string
	OrderIndex   int
	IsFreeTeaser bool
	IsPublished  bool
	Version      int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type StoredPackageSession struct {
	ID              uuid.UUID
	PackageID       uuid.UUID
	SessionCode     TimedSessionCode
	Title           string
	OrderIndex      int
	DurationMinutes int
}

type StoredPackageQuestion struct {
	PackageID        uuid.UUID
	PackageSessionID uuid.UUID
	QuestionID       uuid.UUID
	OrderIndex       int
	PointsWeight     float64
	Question         StoredQuestion
}

type StoredAttempt struct {
	ID                  uuid.UUID
	UserID              uuid.UUID
	PackageID           uuid.UUID
	PackageTitle        string
	LevelID             uuid.UUID
	LevelCode           string
	AttemptNumber       int
	IsFirstAttempt      bool
	Status              AttemptStatus
	StartedAt           time.Time
	ResumeUntil         time.Time
	SubmittedAt         *time.Time
	TotalQuestions      int
	CorrectCount        int
	EstimatedTotalScore int
	EstimatedPassed     bool
	SectionScores       []ScoredSectionResult
}

type StoredSessionAttempt struct {
	ID               uuid.UUID
	AttemptID        uuid.UUID
	PackageSessionID uuid.UUID
	SessionCode      TimedSessionCode
	Title            string
	OrderIndex       int
	DurationMinutes  int
	Status           SessionAttemptStatus
	StartedAt        *time.Time
	ExpiresAt        *time.Time
	SubmittedAt      *time.Time
	QuestionCount    int
	AnsweredCount    int
}

type StoredAnswer struct {
	AttemptID        uuid.UUID
	SessionAttemptID uuid.UUID
	QuestionID       uuid.UUID
	SelectedIndex    int16
	IsCorrect        bool
	PointsEarned     float64
	PointsPossible   float64
	AnsweredAt       time.Time
}

type Repository interface {
	UseTx(tx pgx.Tx) Repository

	// Levels & Media
	GetLevelIDByCode(ctx context.Context, code string) (uuid.UUID, error)
	InsertMedia(ctx context.Context, ref MediaRef, uploadedBy uuid.UUID) (MediaRef, error)
	FindMediaByBucketPath(ctx context.Context, bucket, objectPath string) (MediaRef, bool, error)
	GetMediaByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]MediaRef, error)

	// Stimulus Groups
	ListStimulusGroups(ctx context.Context, f StimulusGroupFilter) ([]StoredStimulusGroup, utils.PaginationMeta, error)
	GetStimulusGroup(ctx context.Context, id uuid.UUID) (StoredStimulusGroup, error)
	GetStimulusGroupsByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]StoredStimulusGroup, error)
	CreateStimulusGroup(ctx context.Context, g StoredStimulusGroup) (StoredStimulusGroup, error)
	UpdateStimulusGroup(ctx context.Context, g StoredStimulusGroup) (StoredStimulusGroup, error)
	UpdateStimulusGroupAudio(ctx context.Context, id uuid.UUID, audioMediaID *uuid.UUID, scriptHash string) error
	DeleteStimulusGroup(ctx context.Context, id uuid.UUID) error

	// Questions
	ListQuestions(ctx context.Context, f QuestionFilter) ([]StoredQuestion, utils.PaginationMeta, error)
	GetQuestion(ctx context.Context, id uuid.UUID) (StoredQuestion, error)
	GetQuestionsByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]StoredQuestion, error)
	CreateQuestion(ctx context.Context, q StoredQuestion) (StoredQuestion, error)
	UpdateQuestion(ctx context.Context, q StoredQuestion, expectedVersion int) (StoredQuestion, error)
	UpdateQuestionAudio(ctx context.Context, id uuid.UUID, audioMediaID *uuid.UUID, scriptHash string, options []StoredOption) error
	DeleteQuestion(ctx context.Context, id uuid.UUID) error

	// Packages
	ListAdminPackages(ctx context.Context, f PackageFilter) ([]AdminPackageSummary, utils.PaginationMeta, error)
	GetPackage(ctx context.Context, id uuid.UUID) (StoredPackage, error)
	GetPackageByCode(ctx context.Context, code string) (StoredPackage, bool, error)
	GetPackageSessions(ctx context.Context, packageID uuid.UUID) ([]StoredPackageSession, error)
	GetPackageQuestions(ctx context.Context, packageID uuid.UUID) ([]StoredPackageQuestion, error)
	GetSessionQuestions(ctx context.Context, packageSessionID uuid.UUID) ([]StoredPackageQuestion, error)
	CreatePackage(ctx context.Context, pkg StoredPackage, sessions []StoredPackageSession) (StoredPackage, error)
	UpdatePackage(ctx context.Context, pkg StoredPackage, expectedVersion int) (StoredPackage, error)
	ReplacePackageQuestions(ctx context.Context, packageID uuid.UUID, assignments []StoredPackageQuestion) error
	SetPackagePublished(ctx context.Context, packageID uuid.UUID, published bool) (StoredPackage, error)
	DeletePackage(ctx context.Context, packageID uuid.UUID) error

	// Student Catalog & Attempts
	ListPublishedPackages(ctx context.Context, userID uuid.UUID, f PackageFilter) ([]StudentPackageSummary, utils.PaginationMeta, error)
	ListUserPackageAttempts(ctx context.Context, userID, packageID uuid.UUID) ([]StudentAttemptHistoryItem, error)
	GetInProgressAttempt(ctx context.Context, userID, packageID uuid.UUID) (StoredAttempt, bool, error)
	GetNextAttemptNumber(ctx context.Context, userID, packageID uuid.UUID) (int, error)
	CreateAttempt(ctx context.Context, att StoredAttempt, sessions []StoredSessionAttempt) (StoredAttempt, error)
	GetAttempt(ctx context.Context, attemptID, userID uuid.UUID) (StoredAttempt, error)
	GetAttemptSessions(ctx context.Context, attemptID uuid.UUID) ([]StoredSessionAttempt, error)
	StartSessionAttempt(ctx context.Context, sessionAttemptID uuid.UUID, startedAt, expiresAt time.Time) error
	CloseSessionAttempt(ctx context.Context, sessionAttemptID uuid.UUID, status SessionAttemptStatus, submittedAt time.Time) error
	UpsertAnswer(ctx context.Context, ans StoredAnswer) error
	GetAttemptAnswers(ctx context.Context, attemptID uuid.UUID) (map[uuid.UUID]StoredAnswer, error)
	FinalizeAttempt(ctx context.Context, attemptID uuid.UUID, status AttemptStatus, submittedAt time.Time, totalQuestions, correctCount, estimatedTotal int, estimatedPassed bool, sectionScores []ScoredSectionResult) error
}

type repository struct {
	q db.Querier
}

func NewRepository(q db.Querier) Repository {
	return &repository{q: q}
}

func (r *repository) UseTx(tx pgx.Tx) Repository {
	return &repository{q: tx}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

func isRaiseException(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "P0001"
}

func (r *repository) GetLevelIDByCode(ctx context.Context, code string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.q.QueryRow(ctx, `SELECT id FROM public.levels WHERE UPPER(code) = $1`, NormalizeLevelCode(code)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

func (r *repository) InsertMedia(ctx context.Context, ref MediaRef, uploadedBy uuid.UUID) (MediaRef, error) {
	if ref.ID == uuid.Nil {
		ref.ID = uuid.New()
	}
	var up *uuid.UUID
	if uploadedBy != uuid.Nil {
		up = &uploadedBy
	}
	err := r.q.QueryRow(ctx, `
		INSERT INTO public.listening_media (id, kind, bucket, object_path, mime_type, size_bytes, uploaded_by, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'ready')
		ON CONFLICT (bucket, object_path) DO UPDATE
		SET size_bytes = EXCLUDED.size_bytes, mime_type = EXCLUDED.mime_type, status = 'ready', updated_at = now()
		RETURNING id, kind, bucket, object_path, mime_type, size_bytes
	`, ref.ID, ref.Kind, ref.Bucket, ref.ObjectPath, ref.MIMEType, ref.SizeBytes, up).Scan(
		&ref.ID, &ref.Kind, &ref.Bucket, &ref.ObjectPath, &ref.MIMEType, &ref.SizeBytes,
	)
	return ref, err
}

func (r *repository) FindMediaByBucketPath(ctx context.Context, bucket, objectPath string) (MediaRef, bool, error) {
	var ref MediaRef
	err := r.q.QueryRow(ctx, `
		SELECT id, kind, bucket, object_path, mime_type, size_bytes
		FROM public.listening_media
		WHERE bucket = $1 AND object_path = $2 AND status = 'ready'
	`, bucket, objectPath).Scan(&ref.ID, &ref.Kind, &ref.Bucket, &ref.ObjectPath, &ref.MIMEType, &ref.SizeBytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return MediaRef{}, false, nil
	}
	if err != nil {
		return MediaRef{}, false, err
	}
	return ref, true, nil
}

func (r *repository) GetMediaByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]MediaRef, error) {
	out := make(map[uuid.UUID]MediaRef, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.q.Query(ctx, `
		SELECT id, kind, bucket, object_path, mime_type, size_bytes
		FROM public.listening_media
		WHERE id = ANY($1::uuid[])
	`, uuidStrings(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m MediaRef
		if err := rows.Scan(&m.ID, &m.Kind, &m.Bucket, &m.ObjectPath, &m.MIMEType, &m.SizeBytes); err != nil {
			return nil, err
		}
		out[m.ID] = m
	}
	return out, rows.Err()
}

// --- Stimulus Groups ---

func (r *repository) ListStimulusGroups(ctx context.Context, f StimulusGroupFilter) ([]StoredStimulusGroup, utils.PaginationMeta, error) {
	where := []string{"1=1"}
	args := []any{}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if lvl := NormalizeLevelCode(f.Level); lvl != "" {
		if lvl == "KANA" {
			where = append(where, "q.placement_stage = 'kana'")
		} else {
			where = append(where, "UPPER(l.code) = "+addArg(lvl))
		}
	}
	if sec := strings.TrimSpace(f.Section); sec != "" {
		where = append(where, "sg.section::text = "+addArg(sec))
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		where = append(where, "sg.title ILIKE "+addArg("%"+s+"%"))
	}
	whereClause := strings.Join(where, " AND ")

	var total int
	if err := r.q.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM public.jlpt_stimulus_groups sg
		JOIN public.levels l ON l.id = sg.level_id
		WHERE `+whereClause, args...).Scan(&total); err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	limitClause := ""
	if f.Pagination.Paginated {
		limitClause = fmt.Sprintf(" LIMIT %s OFFSET %s", addArg(f.Pagination.Limit), addArg(f.Pagination.Offset()))
	}

	rows, err := r.q.Query(ctx, `
		SELECT sg.id, sg.level_id, UPPER(l.code), sg.section::text, sg.title, sg.content_html,
		       sg.image_media_id, sg.audio_media_id, sg.audio_script, sg.audio_script_hash,
		       sg.created_at, sg.updated_at
		FROM public.jlpt_stimulus_groups sg
		JOIN public.levels l ON l.id = sg.level_id
		WHERE `+whereClause+`
		ORDER BY sg.created_at DESC, sg.id`+limitClause, args...)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	defer rows.Close()

	items := make([]StoredStimulusGroup, 0)
	for rows.Next() {
		g, err := scanStimulusGroup(rows)
		if err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		items = append(items, g)
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), rows.Err()
}

func scanStimulusGroup(row pgx.Row) (StoredStimulusGroup, error) {
	var g StoredStimulusGroup
	var sec string
	var scriptRaw []byte
	err := row.Scan(
		&g.ID, &g.LevelID, &g.LevelCode, &sec, &g.Title, &g.ContentHTML,
		&g.ImageMediaID, &g.AudioMediaID, &scriptRaw, &g.AudioScriptHash,
		&g.CreatedAt, &g.UpdatedAt,
	)
	if err != nil {
		return g, err
	}
	g.Section = Section(sec)
	if len(scriptRaw) > 0 {
		_ = json.Unmarshal(scriptRaw, &g.AudioScript)
	}
	if g.AudioScript == nil {
		g.AudioScript = []listening.ScriptTurn{}
	}
	return g, nil
}

func (r *repository) GetStimulusGroup(ctx context.Context, id uuid.UUID) (StoredStimulusGroup, error) {
	row := r.q.QueryRow(ctx, `
		SELECT sg.id, sg.level_id, UPPER(l.code), sg.section::text, sg.title, sg.content_html,
		       sg.image_media_id, sg.audio_media_id, sg.audio_script, sg.audio_script_hash,
		       sg.created_at, sg.updated_at
		FROM public.jlpt_stimulus_groups sg
		JOIN public.levels l ON l.id = sg.level_id
		WHERE sg.id = $1
	`, id)
	g, err := scanStimulusGroup(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredStimulusGroup{}, ErrNotFound
	}
	return g, err
}

func (r *repository) GetStimulusGroupsByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]StoredStimulusGroup, error) {
	out := make(map[uuid.UUID]StoredStimulusGroup, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.q.Query(ctx, `
		SELECT sg.id, sg.level_id, UPPER(l.code), sg.section::text, sg.title, sg.content_html,
		       sg.image_media_id, sg.audio_media_id, sg.audio_script, sg.audio_script_hash,
		       sg.created_at, sg.updated_at
		FROM public.jlpt_stimulus_groups sg
		JOIN public.levels l ON l.id = sg.level_id
		WHERE sg.id = ANY($1::uuid[])
	`, uuidStrings(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		g, err := scanStimulusGroup(rows)
		if err != nil {
			return nil, err
		}
		out[g.ID] = g
	}
	return out, rows.Err()
}

func (r *repository) CreateStimulusGroup(ctx context.Context, g StoredStimulusGroup) (StoredStimulusGroup, error) {
	if g.ID == uuid.Nil {
		g.ID = uuid.New()
	}
	scriptRaw, _ := json.Marshal(g.AudioScript)
	err := r.q.QueryRow(ctx, `
		INSERT INTO public.jlpt_stimulus_groups (
			id, level_id, section, title, content_html, image_media_id, audio_media_id, audio_script, audio_script_hash
		) VALUES ($1, $2, $3::public.jlpt_section, $4, $5, $6, $7, $8::jsonb, $9)
		RETURNING created_at, updated_at
	`, g.ID, g.LevelID, string(g.Section), g.Title, g.ContentHTML, g.ImageMediaID, g.AudioMediaID, string(scriptRaw), g.AudioScriptHash).Scan(&g.CreatedAt, &g.UpdatedAt)
	return g, err
}

func (r *repository) UpdateStimulusGroup(ctx context.Context, g StoredStimulusGroup) (StoredStimulusGroup, error) {
	scriptRaw, _ := json.Marshal(g.AudioScript)
	err := r.q.QueryRow(ctx, `
		UPDATE public.jlpt_stimulus_groups
		SET level_id = $2, section = $3::public.jlpt_section, title = $4, content_html = $5,
		    image_media_id = $6, audio_media_id = $7, audio_script = $8::jsonb, audio_script_hash = $9,
		    updated_at = now()
		WHERE id = $1
		RETURNING created_at, updated_at
	`, g.ID, g.LevelID, string(g.Section), g.Title, g.ContentHTML, g.ImageMediaID, g.AudioMediaID, string(scriptRaw), g.AudioScriptHash).Scan(&g.CreatedAt, &g.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredStimulusGroup{}, ErrNotFound
	}
	return g, err
}

func (r *repository) UpdateStimulusGroupAudio(ctx context.Context, id uuid.UUID, audioMediaID *uuid.UUID, scriptHash string) error {
	tag, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_stimulus_groups
		SET audio_media_id = $2, audio_script_hash = $3, updated_at = now()
		WHERE id = $1
	`, id, audioMediaID, scriptHash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *repository) DeleteStimulusGroup(ctx context.Context, id uuid.UUID) error {
	var refCount int
	if err := r.q.QueryRow(ctx, `SELECT COUNT(*) FROM public.jlpt_questions WHERE stimulus_group_id = $1`, id).Scan(&refCount); err != nil {
		return err
	}
	if refCount > 0 {
		return ErrConflict
	}
	tag, err := r.q.Exec(ctx, `DELETE FROM public.jlpt_stimulus_groups WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Questions ---

func scanQuestion(row pgx.Row) (StoredQuestion, error) {
	var q StoredQuestion
	var levelIDPtr *uuid.UUID
	var sec, mondai, usage string
	var narabekaeRaw, optsRaw, scriptRaw []byte
	var pkgTitle *string
	err := row.Scan(
		&q.ID, &levelIDPtr, &q.LevelCode, &sec, &mondai, &usage, &q.StimulusGroupID,
		&q.PromptText, &q.PromptHTML, &narabekaeRaw, &optsRaw, &q.CorrectIndex,
		&q.ExplanationHTML, &q.PointsWeight, &q.AudioMediaID, &scriptRaw, &q.AudioScriptHash,
		&q.AudioPauseSec, &q.ImageMediaID, &q.GrammarPointID, &q.KanjiID, &q.KotobaID,
		&q.IsActive, &q.Version, &q.CreatedAt, &q.UpdatedAt,
		&q.AssignedPackageID, &pkgTitle,
	)
	if err != nil {
		return q, err
	}
	if levelIDPtr != nil {
		q.LevelID = *levelIDPtr
	}
	q.Section = Section(sec)
	q.MondaiType = MondaiType(mondai)
	q.Usage = QuestionUsage(usage)
	if pkgTitle != nil {
		q.AssignedPackageTitle = *pkgTitle
	}
	if len(narabekaeRaw) > 0 && string(narabekaeRaw) != "null" {
		var ns NarabekaeSlots
		if json.Unmarshal(narabekaeRaw, &ns) == nil {
			q.NarabekaeSlots = &ns
		}
	}
	if len(optsRaw) > 0 {
		_ = json.Unmarshal(optsRaw, &q.Options)
	}
	if q.Options == nil {
		q.Options = []StoredOption{}
	}
	if len(scriptRaw) > 0 {
		_ = json.Unmarshal(scriptRaw, &q.AudioScript)
	}
	if q.AudioScript == nil {
		q.AudioScript = []listening.ScriptTurn{}
	}
	return q, nil
}

const questionSelectColumns = `
	q.id, q.level_id, COALESCE(UPPER(l.code), CASE WHEN q.placement_stage = 'kana' THEN 'KANA' ELSE '' END), q.section::text, q.mondai_type::text, q.usage::text, q.stimulus_group_id,
	q.prompt_text, q.prompt_html, q.narabekae_slots, q.options, q.correct_index,
	q.explanation_html, q.points_weight, q.audio_media_id, q.audio_script, q.audio_script_hash,
	q.audio_pause_sec, q.image_media_id, q.grammar_point_id, q.kanji_id, q.kotoba_id,
	q.is_active, q.version, q.created_at, q.updated_at,
	pq.package_id, mp.title
`

const questionFromJoins = `
	FROM public.jlpt_questions q
	LEFT JOIN public.levels l ON l.id = q.level_id
	LEFT JOIN public.jlpt_mock_package_questions pq ON pq.question_id = q.id
	LEFT JOIN public.jlpt_mock_packages mp ON mp.id = pq.package_id
`

func (r *repository) ListQuestions(ctx context.Context, f QuestionFilter) ([]StoredQuestion, utils.PaginationMeta, error) {
	where := []string{"1=1"}
	args := []any{}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if lvl := NormalizeLevelCode(f.Level); lvl != "" {
		if lvl == "KANA" {
			where = append(where, "q.placement_stage = 'kana'")
		} else {
			where = append(where, "UPPER(l.code) = "+addArg(lvl))
		}
	}
	if sec := strings.TrimSpace(f.Section); sec != "" {
		where = append(where, "q.section::text = "+addArg(sec))
	}
	if mt := strings.TrimSpace(f.MondaiType); mt != "" {
		where = append(where, "q.mondai_type::text = "+addArg(mt))
	}
	if u := strings.TrimSpace(f.Usage); u != "" {
		where = append(where, "q.usage::text = "+addArg(u))
	}
	if f.UnassignedMock {
		where = append(where, "q.usage = 'mock' AND pq.id IS NULL AND q.is_active = true")
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		where = append(where, "q.prompt_text ILIKE "+addArg("%"+s+"%"))
	}
	whereClause := strings.Join(where, " AND ")

	var total int
	if err := r.q.QueryRow(ctx, `SELECT COUNT(*) `+questionFromJoins+` WHERE `+whereClause, args...).Scan(&total); err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	limitClause := ""
	if f.Pagination.Paginated {
		limitClause = fmt.Sprintf(" LIMIT %s OFFSET %s", addArg(f.Pagination.Limit), addArg(f.Pagination.Offset()))
	}

	rows, err := r.q.Query(ctx, `SELECT `+questionSelectColumns+questionFromJoins+` WHERE `+whereClause+` ORDER BY q.created_at DESC, q.id`+limitClause, args...)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	defer rows.Close()

	items := make([]StoredQuestion, 0)
	for rows.Next() {
		q, err := scanQuestion(rows)
		if err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		items = append(items, q)
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), rows.Err()
}

func (r *repository) GetQuestion(ctx context.Context, id uuid.UUID) (StoredQuestion, error) {
	row := r.q.QueryRow(ctx, `SELECT `+questionSelectColumns+questionFromJoins+` WHERE q.id = $1`, id)
	q, err := scanQuestion(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredQuestion{}, ErrNotFound
	}
	return q, err
}

func (r *repository) GetQuestionsByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]StoredQuestion, error) {
	out := make(map[uuid.UUID]StoredQuestion, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.q.Query(ctx, `SELECT `+questionSelectColumns+questionFromJoins+` WHERE q.id = ANY($1::uuid[])`, uuidStrings(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		q, err := scanQuestion(rows)
		if err != nil {
			return nil, err
		}
		out[q.ID] = q
	}
	return out, rows.Err()
}

func uuidStrings(ids []uuid.UUID) []string {
	values := make([]string, len(ids))
	for i, id := range ids {
		values[i] = id.String()
	}
	return values
}

func (r *repository) CreateQuestion(ctx context.Context, q StoredQuestion) (StoredQuestion, error) {
	if q.ID == uuid.Nil {
		q.ID = uuid.New()
	}
	var narabekaeRaw any = nil
	if q.NarabekaeSlots != nil {
		b, _ := json.Marshal(q.NarabekaeSlots)
		narabekaeRaw = string(b)
	}
	optsRaw, _ := json.Marshal(q.Options)
	scriptRaw, _ := json.Marshal(q.AudioScript)

	var levelIDParam any = nil
	if q.LevelID != uuid.Nil {
		levelIDParam = q.LevelID
	}
	var placementStageParam any = nil
	if q.Usage == UsagePlacement {
		if NormalizeLevelCode(q.LevelCode) == "KANA" {
			placementStageParam = "kana"
		} else if q.LevelCode != "" {
			placementStageParam = NormalizeLevelCode(q.LevelCode)
		}
	}

	err := r.q.QueryRow(ctx, `
		INSERT INTO public.jlpt_questions (
			id, level_id, section, mondai_type, usage, placement_stage, stimulus_group_id,
			prompt_text, prompt_html, narabekae_slots, options, correct_index,
			explanation_html, points_weight, audio_media_id, audio_script, audio_script_hash,
			audio_pause_sec, image_media_id, grammar_point_id, kanji_id, kotoba_id, is_active
		) VALUES (
			$1, $2, $3::public.jlpt_section, $4::public.jlpt_mondai_type, $5::public.jlpt_question_usage, $6::public.jlpt_placement_stage, $7,
			$8, $9, $10::jsonb, $11::jsonb, $12,
			$13, $14, $15, $16::jsonb, $17,
			$18, $19, $20, $21, $22, $23
		)
		RETURNING version, created_at, updated_at
	`,
		q.ID, levelIDParam, string(q.Section), string(q.MondaiType), string(q.Usage), placementStageParam, q.StimulusGroupID,
		q.PromptText, q.PromptHTML, narabekaeRaw, string(optsRaw), q.CorrectIndex,
		q.ExplanationHTML, q.PointsWeight, q.AudioMediaID, string(scriptRaw), q.AudioScriptHash,
		q.AudioPauseSec, q.ImageMediaID, q.GrammarPointID, q.KanjiID, q.KotobaID, q.IsActive,
	).Scan(&q.Version, &q.CreatedAt, &q.UpdatedAt)
	if isForeignKeyViolation(err) {
		return StoredQuestion{}, FieldErrors{"reference": "Referensi stimulus/media/materi tidak ditemukan."}
	}
	return q, err
}

func (r *repository) UpdateQuestion(ctx context.Context, q StoredQuestion, expectedVersion int) (StoredQuestion, error) {
	var narabekaeRaw any = nil
	if q.NarabekaeSlots != nil {
		b, _ := json.Marshal(q.NarabekaeSlots)
		narabekaeRaw = string(b)
	}
	optsRaw, _ := json.Marshal(q.Options)
	scriptRaw, _ := json.Marshal(q.AudioScript)

	var levelIDParam any = nil
	if q.LevelID != uuid.Nil {
		levelIDParam = q.LevelID
	}
	var placementStageParam any = nil
	if q.Usage == UsagePlacement {
		if NormalizeLevelCode(q.LevelCode) == "KANA" {
			placementStageParam = "kana"
		} else if q.LevelCode != "" {
			placementStageParam = NormalizeLevelCode(q.LevelCode)
		}
	}

	err := r.q.QueryRow(ctx, `
		UPDATE public.jlpt_questions
		SET level_id = $2, section = $3::public.jlpt_section, mondai_type = $4::public.jlpt_mondai_type,
		    usage = $5::public.jlpt_question_usage, placement_stage = $6::public.jlpt_placement_stage, stimulus_group_id = $7,
		    prompt_text = $8, prompt_html = $9, narabekae_slots = $10::jsonb, options = $11::jsonb,
		    correct_index = $12, explanation_html = $13, points_weight = $14,
		    audio_media_id = $15, audio_script = $16::jsonb, audio_script_hash = $17,
		    audio_pause_sec = $18, image_media_id = $19, grammar_point_id = $20,
		    kanji_id = $21, kotoba_id = $22, is_active = $23,
		    version = version + 1, updated_at = now()
		WHERE id = $1 AND ($24 = 0 OR version = $24)
		RETURNING version, created_at, updated_at
	`,
		q.ID, levelIDParam, string(q.Section), string(q.MondaiType), string(q.Usage), placementStageParam, q.StimulusGroupID,
		q.PromptText, q.PromptHTML, narabekaeRaw, string(optsRaw), q.CorrectIndex,
		q.ExplanationHTML, q.PointsWeight, q.AudioMediaID, string(scriptRaw), q.AudioScriptHash,
		q.AudioPauseSec, q.ImageMediaID, q.GrammarPointID, q.KanjiID, q.KotobaID, q.IsActive,
		expectedVersion,
	).Scan(&q.Version, &q.CreatedAt, &q.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		_ = r.q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM public.jlpt_questions WHERE id = $1)`, q.ID).Scan(&exists)
		if exists {
			return StoredQuestion{}, ErrConflict
		}
		return StoredQuestion{}, ErrNotFound
	}
	if isRaiseException(err) {
		return StoredQuestion{}, ErrConflict
	}
	if isForeignKeyViolation(err) {
		return StoredQuestion{}, FieldErrors{"reference": "Referensi stimulus/media/materi tidak ditemukan."}
	}
	return q, err
}

func (r *repository) UpdateQuestionAudio(ctx context.Context, id uuid.UUID, audioMediaID *uuid.UUID, scriptHash string, options []StoredOption) error {
	optsRaw, _ := json.Marshal(options)
	tag, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_questions
		SET audio_media_id = $2, audio_script_hash = $3, options = $4::jsonb, updated_at = now()
		WHERE id = $1
	`, id, audioMediaID, scriptHash, string(optsRaw))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *repository) DeleteQuestion(ctx context.Context, id uuid.UUID) error {
	tag, err := r.q.Exec(ctx, `DELETE FROM public.jlpt_questions WHERE id = $1`, id)
	if isForeignKeyViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Packages ---

func (r *repository) ListAdminPackages(ctx context.Context, f PackageFilter) ([]AdminPackageSummary, utils.PaginationMeta, error) {
	where := []string{"1=1"}
	args := []any{}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if lvl := NormalizeLevelCode(f.Level); lvl != "" {
		if lvl == "KANA" {
			where = append(where, "q.placement_stage = 'kana'")
		} else {
			where = append(where, "UPPER(l.code) = "+addArg(lvl))
		}
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		where = append(where, "(p.title ILIKE "+addArg("%"+s+"%")+" OR p.code ILIKE "+addArg("%"+s+"%")+")")
	}
	whereClause := strings.Join(where, " AND ")

	var total int
	if err := r.q.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM public.jlpt_mock_packages p
		JOIN public.levels l ON l.id = p.level_id
		WHERE `+whereClause, args...).Scan(&total); err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	limitClause := ""
	if f.Pagination.Paginated {
		limitClause = fmt.Sprintf(" LIMIT %s OFFSET %s", addArg(f.Pagination.Limit), addArg(f.Pagination.Offset()))
	}

	rows, err := r.q.Query(ctx, `
		SELECT p.id, p.code, p.title, p.description, UPPER(l.code), p.order_index,
		       p.is_free_teaser, p.is_published, p.version, p.created_at, p.updated_at,
		       COALESCE((SELECT COUNT(*) FROM public.jlpt_mock_package_questions pq WHERE pq.package_id = p.id), 0),
		       COALESCE((SELECT SUM(ps.duration_minutes) FROM public.jlpt_mock_package_sessions ps WHERE ps.package_id = p.id), 0)
		FROM public.jlpt_mock_packages p
		JOIN public.levels l ON l.id = p.level_id
		WHERE `+whereClause+`
		ORDER BY l.order_index ASC, p.order_index ASC, p.created_at ASC`+limitClause, args...)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	defer rows.Close()

	items := make([]AdminPackageSummary, 0)
	for rows.Next() {
		var item AdminPackageSummary
		if err := rows.Scan(
			&item.ID, &item.Code, &item.Title, &item.Description, &item.Level,
			&item.OrderIndex, &item.IsFreeTeaser, &item.IsPublished, &item.Version,
			&item.CreatedAt, &item.UpdatedAt, &item.TotalQuestions, &item.TotalDurationMinutes,
		); err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		items = append(items, item)
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), rows.Err()
}

func (r *repository) GetPackage(ctx context.Context, id uuid.UUID) (StoredPackage, error) {
	var p StoredPackage
	err := r.q.QueryRow(ctx, `
		SELECT p.id, p.level_id, UPPER(l.code), p.code, p.title, p.description,
		       p.order_index, p.is_free_teaser, p.is_published, p.version, p.created_at, p.updated_at
		FROM public.jlpt_mock_packages p
		JOIN public.levels l ON l.id = p.level_id
		WHERE p.id = $1
	`, id).Scan(
		&p.ID, &p.LevelID, &p.LevelCode, &p.Code, &p.Title, &p.Description,
		&p.OrderIndex, &p.IsFreeTeaser, &p.IsPublished, &p.Version, &p.CreatedAt, &p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredPackage{}, ErrNotFound
	}
	return p, err
}

func (r *repository) GetPackageByCode(ctx context.Context, code string) (StoredPackage, bool, error) {
	var p StoredPackage
	err := r.q.QueryRow(ctx, `
		SELECT p.id, p.level_id, UPPER(l.code), p.code, p.title, p.description,
		       p.order_index, p.is_free_teaser, p.is_published, p.version, p.created_at, p.updated_at
		FROM public.jlpt_mock_packages p
		JOIN public.levels l ON l.id = p.level_id
		WHERE p.code = $1
	`, code).Scan(
		&p.ID, &p.LevelID, &p.LevelCode, &p.Code, &p.Title, &p.Description,
		&p.OrderIndex, &p.IsFreeTeaser, &p.IsPublished, &p.Version, &p.CreatedAt, &p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredPackage{}, false, nil
	}
	if err != nil {
		return StoredPackage{}, false, err
	}
	return p, true, nil
}

func (r *repository) GetPackageSessions(ctx context.Context, packageID uuid.UUID) ([]StoredPackageSession, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id, package_id, session_code::text, title, order_index, duration_minutes
		FROM public.jlpt_mock_package_sessions
		WHERE package_id = $1
		ORDER BY order_index ASC
	`, packageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]StoredPackageSession, 0)
	for rows.Next() {
		var s StoredPackageSession
		var code string
		if err := rows.Scan(&s.ID, &s.PackageID, &code, &s.Title, &s.OrderIndex, &s.DurationMinutes); err != nil {
			return nil, err
		}
		s.SessionCode = TimedSessionCode(code)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *repository) GetPackageQuestions(ctx context.Context, packageID uuid.UUID) ([]StoredPackageQuestion, error) {
	rows, err := r.q.Query(ctx, `
		SELECT pq.package_id, pq.package_session_id, pq.question_id, pq.order_index, pq.points_weight,
		       `+questionSelectColumns+`
		FROM public.jlpt_mock_package_questions pq
		JOIN public.jlpt_questions q ON q.id = pq.question_id
		JOIN public.levels l ON l.id = q.level_id
		LEFT JOIN public.jlpt_mock_packages mp ON mp.id = pq.package_id
		WHERE pq.package_id = $1
		ORDER BY pq.package_session_id, pq.order_index ASC
	`, packageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPackageQuestions(rows)
}

func (r *repository) GetSessionQuestions(ctx context.Context, packageSessionID uuid.UUID) ([]StoredPackageQuestion, error) {
	rows, err := r.q.Query(ctx, `
		SELECT pq.package_id, pq.package_session_id, pq.question_id, pq.order_index, pq.points_weight,
		       `+questionSelectColumns+`
		FROM public.jlpt_mock_package_questions pq
		JOIN public.jlpt_questions q ON q.id = pq.question_id
		JOIN public.levels l ON l.id = q.level_id
		LEFT JOIN public.jlpt_mock_packages mp ON mp.id = pq.package_id
		WHERE pq.package_session_id = $1
		ORDER BY pq.order_index ASC
	`, packageSessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPackageQuestions(rows)
}

func scanPackageQuestions(rows pgx.Rows) ([]StoredPackageQuestion, error) {
	out := make([]StoredPackageQuestion, 0)
	for rows.Next() {
		var pq StoredPackageQuestion
		var q StoredQuestion
		var sec, mondai, usage string
		var narabekaeRaw, optsRaw, scriptRaw []byte
		var pkgTitle *string
		if err := rows.Scan(
			&pq.PackageID, &pq.PackageSessionID, &pq.QuestionID, &pq.OrderIndex, &pq.PointsWeight,
			&q.ID, &q.LevelID, &q.LevelCode, &sec, &mondai, &usage, &q.StimulusGroupID,
			&q.PromptText, &q.PromptHTML, &narabekaeRaw, &optsRaw, &q.CorrectIndex,
			&q.ExplanationHTML, &q.PointsWeight, &q.AudioMediaID, &scriptRaw, &q.AudioScriptHash,
			&q.AudioPauseSec, &q.ImageMediaID, &q.GrammarPointID, &q.KanjiID, &q.KotobaID,
			&q.IsActive, &q.Version, &q.CreatedAt, &q.UpdatedAt,
			&q.AssignedPackageID, &pkgTitle,
		); err != nil {
			return nil, err
		}
		q.Section = Section(sec)
		q.MondaiType = MondaiType(mondai)
		q.Usage = QuestionUsage(usage)
		if pkgTitle != nil {
			q.AssignedPackageTitle = *pkgTitle
		}
		if len(narabekaeRaw) > 0 && string(narabekaeRaw) != "null" {
			var ns NarabekaeSlots
			if json.Unmarshal(narabekaeRaw, &ns) == nil {
				q.NarabekaeSlots = &ns
			}
		}
		if len(optsRaw) > 0 {
			_ = json.Unmarshal(optsRaw, &q.Options)
		}
		if q.Options == nil {
			q.Options = []StoredOption{}
		}
		if len(scriptRaw) > 0 {
			_ = json.Unmarshal(scriptRaw, &q.AudioScript)
		}
		if q.AudioScript == nil {
			q.AudioScript = []listening.ScriptTurn{}
		}
		pq.Question = q
		out = append(out, pq)
	}
	return out, rows.Err()
}

func (r *repository) CreatePackage(ctx context.Context, pkg StoredPackage, sessions []StoredPackageSession) (StoredPackage, error) {
	if pkg.ID == uuid.Nil {
		pkg.ID = uuid.New()
	}
	err := r.q.QueryRow(ctx, `
		INSERT INTO public.jlpt_mock_packages (id, level_id, code, title, description, order_index, is_free_teaser, is_published)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING version, created_at, updated_at
	`, pkg.ID, pkg.LevelID, pkg.Code, pkg.Title, pkg.Description, pkg.OrderIndex, pkg.IsFreeTeaser, pkg.IsPublished).Scan(&pkg.Version, &pkg.CreatedAt, &pkg.UpdatedAt)
	if isUniqueViolation(err) {
		return StoredPackage{}, ErrConflict
	}
	if err != nil {
		return StoredPackage{}, err
	}
	for _, s := range sessions {
		sid := s.ID
		if sid == uuid.Nil {
			sid = uuid.New()
		}
		if _, err := r.q.Exec(ctx, `
			INSERT INTO public.jlpt_mock_package_sessions (id, package_id, session_code, title, order_index, duration_minutes)
			VALUES ($1, $2, $3::public.jlpt_timed_session_code, $4, $5, $6)
		`, sid, pkg.ID, string(s.SessionCode), s.Title, s.OrderIndex, s.DurationMinutes); err != nil {
			return StoredPackage{}, err
		}
	}
	return pkg, nil
}

func (r *repository) UpdatePackage(ctx context.Context, pkg StoredPackage, expectedVersion int) (StoredPackage, error) {
	err := r.q.QueryRow(ctx, `
		UPDATE public.jlpt_mock_packages
		SET title = $2, description = $3, order_index = $4, is_free_teaser = $5,
		    version = version + 1, updated_at = now()
		WHERE id = $1 AND ($6 = 0 OR version = $6)
		RETURNING version, created_at, updated_at
	`, pkg.ID, pkg.Title, pkg.Description, pkg.OrderIndex, pkg.IsFreeTeaser, expectedVersion).Scan(&pkg.Version, &pkg.CreatedAt, &pkg.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		_ = r.q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM public.jlpt_mock_packages WHERE id = $1)`, pkg.ID).Scan(&exists)
		if exists {
			return StoredPackage{}, ErrConflict
		}
		return StoredPackage{}, ErrNotFound
	}
	return pkg, err
}

func (r *repository) ReplacePackageQuestions(ctx context.Context, packageID uuid.UUID, assignments []StoredPackageQuestion) error {
	if _, err := r.q.Exec(ctx, `DELETE FROM public.jlpt_mock_package_questions WHERE package_id = $1`, packageID); err != nil {
		return err
	}
	for _, a := range assignments {
		if _, err := r.q.Exec(ctx, `
			INSERT INTO public.jlpt_mock_package_questions (id, package_id, package_session_id, question_id, order_index, points_weight)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, uuid.New(), packageID, a.PackageSessionID, a.QuestionID, a.OrderIndex, a.PointsWeight); err != nil {
			if isUniqueViolation(err) || isRaiseException(err) {
				return ErrConflict
			}
			return err
		}
	}
	return nil
}

func (r *repository) SetPackagePublished(ctx context.Context, packageID uuid.UUID, published bool) (StoredPackage, error) {
	tag, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_mock_packages
		SET is_published = $2, version = version + 1, updated_at = now()
		WHERE id = $1
	`, packageID, published)
	if err != nil {
		return StoredPackage{}, err
	}
	if tag.RowsAffected() == 0 {
		return StoredPackage{}, ErrNotFound
	}
	return r.GetPackage(ctx, packageID)
}

func (r *repository) DeletePackage(ctx context.Context, packageID uuid.UUID) error {
	tag, err := r.q.Exec(ctx, `DELETE FROM public.jlpt_mock_packages WHERE id = $1`, packageID)
	if isForeignKeyViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Student Catalog & Attempts ---

func (r *repository) ListPublishedPackages(ctx context.Context, userID uuid.UUID, f PackageFilter) ([]StudentPackageSummary, utils.PaginationMeta, error) {
	countWhere := []string{"p.is_published = true"}
	countArgs := []any{}
	where := []string{"p.is_published = true"}
	args := []any{userID}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if lvl := NormalizeLevelCode(f.Level); lvl != "" {
		countArgs = append(countArgs, lvl)
		countWhere = append(countWhere, fmt.Sprintf("UPPER(l.code) = $%d", len(countArgs)))
		where = append(where, "UPPER(l.code) = "+addArg(lvl))
	}
	countWhereClause := strings.Join(countWhere, " AND ")
	whereClause := strings.Join(where, " AND ")

	var total int
	if err := r.q.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM public.jlpt_mock_packages p
		JOIN public.levels l ON l.id = p.level_id
		WHERE `+countWhereClause, countArgs...).Scan(&total); err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	limitClause := ""
	if f.Pagination.Paginated {
		limitClause = fmt.Sprintf(" LIMIT %s OFFSET %s", addArg(f.Pagination.Limit), addArg(f.Pagination.Offset()))
	}

	rows, err := r.q.Query(ctx, `
		SELECT p.id, p.level_id, p.code, p.title, p.description, UPPER(l.code),
		       p.order_index, p.is_free_teaser,
		       COALESCE((SELECT COUNT(*) FROM public.jlpt_mock_package_questions pq WHERE pq.package_id = p.id), 0),
		       COALESCE((SELECT SUM(ps.duration_minutes) FROM public.jlpt_mock_package_sessions ps WHERE ps.package_id = p.id), 0),
		       COALESCE((SELECT COUNT(*) FROM public.jlpt_mock_attempts a WHERE a.package_id = p.id AND a.user_id = $1 AND a.status IN ('submitted', 'expired')), 0),
		       (SELECT MAX(a.estimated_total_score) FROM public.jlpt_mock_attempts a WHERE a.package_id = p.id AND a.user_id = $1 AND a.status IN ('submitted', 'expired')),
		       (SELECT BOOL_OR(a.estimated_passed) FROM public.jlpt_mock_attempts a WHERE a.package_id = p.id AND a.user_id = $1 AND a.status IN ('submitted', 'expired')),
		       (SELECT a.id FROM public.jlpt_mock_attempts a WHERE a.package_id = p.id AND a.user_id = $1 AND a.status = 'in_progress' AND a.resume_until > now() ORDER BY a.started_at DESC LIMIT 1),
		       (SELECT a.resume_until FROM public.jlpt_mock_attempts a WHERE a.package_id = p.id AND a.user_id = $1 AND a.status = 'in_progress' AND a.resume_until > now() ORDER BY a.started_at DESC LIMIT 1)
		FROM public.jlpt_mock_packages p
		JOIN public.levels l ON l.id = p.level_id
		WHERE `+whereClause+`
		ORDER BY l.order_index ASC, p.order_index ASC, p.created_at ASC`+limitClause, args...)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	defer rows.Close()

	items := make([]StudentPackageSummary, 0)
	for rows.Next() {
		var item StudentPackageSummary
		if err := rows.Scan(
			&item.ID, &item.levelID, &item.Code, &item.Title, &item.Description, &item.Level,
			&item.OrderIndex, &item.isFreeTeaser, &item.TotalQuestions, &item.TotalDurationMinutes,
			&item.AttemptsCount, &item.BestEstimatedScore, &item.BestEstimatedPassed,
			&item.InProgressAttemptID, &item.InProgressResumeUntil,
		); err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		item.IsFree = item.isFreeTeaser || item.OrderIndex == 0
		item.Sessions = []StudentPackageSessionInfo{}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	// Populate session summaries for listed packages
	for i := range items {
		sRows, err := r.q.Query(ctx, `
			SELECT ps.id, ps.session_code::text, ps.title, ps.order_index, ps.duration_minutes,
			       COALESCE((SELECT COUNT(*) FROM public.jlpt_mock_package_questions pq WHERE pq.package_session_id = ps.id), 0)
			FROM public.jlpt_mock_package_sessions ps
			WHERE ps.package_id = $1
			ORDER BY ps.order_index ASC
		`, items[i].ID)
		if err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		for sRows.Next() {
			var si StudentPackageSessionInfo
			var code string
			if err := sRows.Scan(&si.ID, &code, &si.Title, &si.OrderIndex, &si.DurationMinutes, &si.QuestionCount); err != nil {
				sRows.Close()
				return nil, utils.PaginationMeta{}, err
			}
			si.SessionCode = TimedSessionCode(code)
			items[i].Sessions = append(items[i].Sessions, si)
		}
		sRows.Close()
	}

	return items, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (r *repository) ListUserPackageAttempts(ctx context.Context, userID, packageID uuid.UUID) ([]StudentAttemptHistoryItem, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id, attempt_number, is_first_attempt, status::text,
		       estimated_total_score, estimated_passed, started_at, submitted_at, resume_until
		FROM public.jlpt_mock_attempts
		WHERE user_id = $1 AND package_id = $2
		ORDER BY attempt_number DESC
	`, userID, packageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]StudentAttemptHistoryItem, 0)
	for rows.Next() {
		var h StudentAttemptHistoryItem
		var st string
		if err := rows.Scan(
			&h.AttemptID, &h.AttemptNumber, &h.IsFirstAttempt, &st,
			&h.EstimatedTotalScore, &h.EstimatedPassed, &h.StartedAt, &h.SubmittedAt, &h.ResumeUntil,
		); err != nil {
			return nil, err
		}
		h.Status = AttemptStatus(st)
		out = append(out, h)
	}
	return out, rows.Err()
}

func scanAttempt(row pgx.Row) (StoredAttempt, error) {
	var a StoredAttempt
	var st string
	var scoresRaw []byte
	err := row.Scan(
		&a.ID, &a.UserID, &a.PackageID, &a.PackageTitle, &a.LevelID, &a.LevelCode,
		&a.AttemptNumber, &a.IsFirstAttempt, &st, &a.StartedAt, &a.ResumeUntil, &a.SubmittedAt,
		&a.TotalQuestions, &a.CorrectCount, &a.EstimatedTotalScore, &a.EstimatedPassed, &scoresRaw,
	)
	if err != nil {
		return a, err
	}
	a.Status = AttemptStatus(st)
	if len(scoresRaw) > 0 {
		_ = json.Unmarshal(scoresRaw, &a.SectionScores)
	}
	if a.SectionScores == nil {
		a.SectionScores = []ScoredSectionResult{}
	}
	return a, nil
}

func (r *repository) GetInProgressAttempt(ctx context.Context, userID, packageID uuid.UUID) (StoredAttempt, bool, error) {
	row := r.q.QueryRow(ctx, `
		SELECT a.id, a.user_id, a.package_id, p.title, p.level_id, UPPER(l.code),
		       a.attempt_number, a.is_first_attempt, a.status::text, a.started_at, a.resume_until, a.submitted_at,
		       a.total_questions, a.correct_count, a.estimated_total_score, a.estimated_passed, a.section_scores
		FROM public.jlpt_mock_attempts a
		JOIN public.jlpt_mock_packages p ON p.id = a.package_id
		JOIN public.levels l ON l.id = p.level_id
		WHERE a.user_id = $1 AND a.package_id = $2 AND a.status = 'in_progress'
		ORDER BY a.started_at DESC
		LIMIT 1
	`, userID, packageID)
	a, err := scanAttempt(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredAttempt{}, false, nil
	}
	if err != nil {
		return StoredAttempt{}, false, err
	}
	return a, true, nil
}

func (r *repository) GetNextAttemptNumber(ctx context.Context, userID, packageID uuid.UUID) (int, error) {
	var maxNum int
	err := r.q.QueryRow(ctx, `
		SELECT COALESCE(MAX(attempt_number), 0)
		FROM public.jlpt_mock_attempts
		WHERE user_id = $1 AND package_id = $2
	`, userID, packageID).Scan(&maxNum)
	return maxNum + 1, err
}

func (r *repository) CreateAttempt(ctx context.Context, att StoredAttempt, sessions []StoredSessionAttempt) (StoredAttempt, error) {
	if att.ID == uuid.Nil {
		att.ID = uuid.New()
	}
	if _, err := r.q.Exec(ctx, `
		INSERT INTO public.jlpt_mock_attempts (
			id, user_id, package_id, attempt_number, is_first_attempt, status,
			started_at, resume_until, total_questions
		) VALUES ($1, $2, $3, $4, $5, $6::public.jlpt_attempt_status, $7, $8, $9)
	`, att.ID, att.UserID, att.PackageID, att.AttemptNumber, att.IsFirstAttempt, string(att.Status),
		att.StartedAt, att.ResumeUntil, att.TotalQuestions); err != nil {
		return StoredAttempt{}, err
	}

	for _, sa := range sessions {
		sid := sa.ID
		if sid == uuid.Nil {
			sid = uuid.New()
		}
		if _, err := r.q.Exec(ctx, `
			INSERT INTO public.jlpt_mock_session_attempts (
				id, attempt_id, package_session_id, session_code, order_index, duration_minutes, status
			) VALUES ($1, $2, $3, $4::public.jlpt_timed_session_code, $5, $6, $7::public.jlpt_session_attempt_status)
		`, sid, att.ID, sa.PackageSessionID, string(sa.SessionCode), sa.OrderIndex, sa.DurationMinutes, string(sa.Status)); err != nil {
			return StoredAttempt{}, err
		}
	}
	return att, nil
}

func (r *repository) GetAttempt(ctx context.Context, attemptID, userID uuid.UUID) (StoredAttempt, error) {
	row := r.q.QueryRow(ctx, `
		SELECT a.id, a.user_id, a.package_id, p.title, p.level_id, UPPER(l.code),
		       a.attempt_number, a.is_first_attempt, a.status::text, a.started_at, a.resume_until, a.submitted_at,
		       a.total_questions, a.correct_count, a.estimated_total_score, a.estimated_passed, a.section_scores
		FROM public.jlpt_mock_attempts a
		JOIN public.jlpt_mock_packages p ON p.id = a.package_id
		JOIN public.levels l ON l.id = p.level_id
		WHERE a.id = $1 AND a.user_id = $2
	`, attemptID, userID)
	a, err := scanAttempt(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredAttempt{}, ErrNotFound
	}
	return a, err
}

func (r *repository) GetAttemptSessions(ctx context.Context, attemptID uuid.UUID) ([]StoredSessionAttempt, error) {
	rows, err := r.q.Query(ctx, `
		SELECT sa.id, sa.attempt_id, sa.package_session_id, sa.session_code::text, ps.title,
		       sa.order_index, sa.duration_minutes, sa.status::text, sa.started_at, sa.expires_at, sa.submitted_at,
		       COALESCE((SELECT COUNT(*) FROM public.jlpt_mock_package_questions pq WHERE pq.package_session_id = sa.package_session_id), 0),
		       COALESCE((SELECT COUNT(*) FROM public.jlpt_mock_answers ans WHERE ans.session_attempt_id = sa.id), 0)
		FROM public.jlpt_mock_session_attempts sa
		JOIN public.jlpt_mock_package_sessions ps ON ps.id = sa.package_session_id
		WHERE sa.attempt_id = $1
		ORDER BY sa.order_index ASC
	`, attemptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]StoredSessionAttempt, 0)
	for rows.Next() {
		var s StoredSessionAttempt
		var code, st string
		if err := rows.Scan(
			&s.ID, &s.AttemptID, &s.PackageSessionID, &code, &s.Title,
			&s.OrderIndex, &s.DurationMinutes, &st, &s.StartedAt, &s.ExpiresAt, &s.SubmittedAt,
			&s.QuestionCount, &s.AnsweredCount,
		); err != nil {
			return nil, err
		}
		s.SessionCode = TimedSessionCode(code)
		s.Status = SessionAttemptStatus(st)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *repository) StartSessionAttempt(ctx context.Context, sessionAttemptID uuid.UUID, startedAt, expiresAt time.Time) error {
	tag, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_mock_session_attempts
		SET status = 'in_progress', started_at = $2, expires_at = $3
		WHERE id = $1 AND status = 'not_started'
	`, sessionAttemptID, startedAt, expiresAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrSessionLocked
	}
	return nil
}

func (r *repository) CloseSessionAttempt(ctx context.Context, sessionAttemptID uuid.UUID, status SessionAttemptStatus, submittedAt time.Time) error {
	_, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_mock_session_attempts
		SET status = $2::public.jlpt_session_attempt_status, submitted_at = $3
		WHERE id = $1 AND status IN ('not_started', 'in_progress')
	`, sessionAttemptID, string(status), submittedAt)
	return err
}

func (r *repository) UpsertAnswer(ctx context.Context, ans StoredAnswer) error {
	_, err := r.q.Exec(ctx, `
		INSERT INTO public.jlpt_mock_answers (
			id, attempt_id, session_attempt_id, question_id, selected_index,
			is_correct, points_earned, points_possible, answered_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (attempt_id, question_id) DO UPDATE
		SET selected_index = EXCLUDED.selected_index,
		    is_correct = EXCLUDED.is_correct,
		    points_earned = EXCLUDED.points_earned,
		    points_possible = EXCLUDED.points_possible,
		    answered_at = EXCLUDED.answered_at
	`, uuid.New(), ans.AttemptID, ans.SessionAttemptID, ans.QuestionID, ans.SelectedIndex,
		ans.IsCorrect, ans.PointsEarned, ans.PointsPossible, ans.AnsweredAt)
	return err
}

func (r *repository) GetAttemptAnswers(ctx context.Context, attemptID uuid.UUID) (map[uuid.UUID]StoredAnswer, error) {
	rows, err := r.q.Query(ctx, `
		SELECT attempt_id, session_attempt_id, question_id, selected_index,
		       is_correct, points_earned, points_possible, answered_at
		FROM public.jlpt_mock_answers
		WHERE attempt_id = $1
	`, attemptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[uuid.UUID]StoredAnswer)
	for rows.Next() {
		var a StoredAnswer
		if err := rows.Scan(
			&a.AttemptID, &a.SessionAttemptID, &a.QuestionID, &a.SelectedIndex,
			&a.IsCorrect, &a.PointsEarned, &a.PointsPossible, &a.AnsweredAt,
		); err != nil {
			return nil, err
		}
		out[a.QuestionID] = a
	}
	return out, rows.Err()
}

func (r *repository) FinalizeAttempt(
	ctx context.Context,
	attemptID uuid.UUID,
	status AttemptStatus,
	submittedAt time.Time,
	totalQuestions, correctCount, estimatedTotal int,
	estimatedPassed bool,
	sectionScores []ScoredSectionResult,
) error {
	scoresRaw, _ := json.Marshal(sectionScores)
	_, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_mock_attempts
		SET status = $2::public.jlpt_attempt_status,
		    submitted_at = $3,
		    total_questions = $4,
		    correct_count = $5,
		    estimated_total_score = $6,
		    estimated_passed = $7,
		    section_scores = $8::jsonb,
		    updated_at = now()
		WHERE id = $1
	`, attemptID, string(status), submittedAt, totalQuestions, correctCount, estimatedTotal, estimatedPassed, scoresRaw)
	return err
}
