package jlpt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/grammar"
	"nihon-no-hikari-api/internal/kanji"
	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type MondaiRawCount struct {
	Section        Section
	MondaiType     MondaiType
	TotalAnswers   int
	CorrectAnswers int
}

type MistakesRepository interface {
	UseTx(tx pgx.Tx) MistakesRepository
	GetUserTimezone(ctx context.Context, userID uuid.UUID) (string, error)
	UpsertMistake(ctx context.Context, userID uuid.UUID, sourceType MistakeSourceType, itemKey string, sourceContext MistakeSourceContext, levelCode, section, mondaiType string, wrongAt time.Time) error
	InsertMondaiAnswerLog(ctx context.Context, in MondaiAnswerLogInput) error
	GetMistakeCounts(ctx context.Context, userID uuid.UUID) (MistakeCounts, error)
	ListMistakes(ctx context.Context, userID uuid.UUID, f MistakeFilter) ([]StoredMistakeItem, utils.PaginationMeta, error)
	GetMistake(ctx context.Context, userID, mistakeID uuid.UUID) (StoredMistakeItem, error)
	UpdateMistakeStatus(ctx context.Context, userID, mistakeID uuid.UUID, status MistakeStatus, archivedAt *time.Time) (StoredMistakeItem, error)
	ListActiveMistakesForReview(ctx context.Context, userID uuid.UUID, f MistakeFilter, limit int) ([]StoredMistakeItem, int, error)
	ApplyMistakeReviewResult(ctx context.Context, mistakeID uuid.UUID, eval MistakeReviewEvaluation) error
	ResolveSourcePayload(ctx context.Context, item StoredMistakeItem, storage listening.MediaStorage) (ResolvedSourcePayload, bool, error)
	GetLessonQuestionLevel(ctx context.Context, questionID uuid.UUID) (string, error)
	GetMondaiAccuracyCounts(ctx context.Context, userID uuid.UUID, levelCode string) ([]MondaiRawCount, error)
	GetWeaknessRecommendations(ctx context.Context, userID uuid.UUID, levelCode string) ([]WeaknessRecommendation, error)
}

type mistakesRepository struct {
	q db.Querier
}

func NewMistakesRepository(q db.Querier) MistakesRepository {
	return &mistakesRepository{q: q}
}

func (r *mistakesRepository) UseTx(tx pgx.Tx) MistakesRepository {
	return &mistakesRepository{q: tx}
}

func (r *mistakesRepository) GetUserTimezone(ctx context.Context, userID uuid.UUID) (string, error) {
	var tz string
	err := r.q.QueryRow(ctx, `SELECT COALESCE(NULLIF(timezone, ''), $2) FROM public.users WHERE id = $1`, userID, activity.DefaultTimezone).Scan(&tz)
	if errors.Is(err, pgx.ErrNoRows) {
		return activity.DefaultTimezone, nil
	}
	return tz, err
}

func (r *mistakesRepository) UpsertMistake(
	ctx context.Context,
	userID uuid.UUID,
	sourceType MistakeSourceType,
	itemKey string,
	sourceContext MistakeSourceContext,
	levelCode, section, mondaiType string,
	wrongAt time.Time,
) error {
	_, err := r.q.Exec(ctx, `
		INSERT INTO public.mistake_items (
			id, user_id, source_type, item_key, source_context,
			level_code, section, mondai_type, status, wrong_count,
			consecutive_correct_days, last_wrong_at, created_at, updated_at
		) VALUES (
			$1, $2, $3::public.mistake_source_type, $4, $5::public.mistake_source_context,
			$6, $7, $8, 'active', 1, 0, $9, $9, $9
		)
		ON CONFLICT (user_id, source_type, item_key) DO UPDATE
		SET source_context = EXCLUDED.source_context,
		    level_code = CASE WHEN EXCLUDED.level_code <> '' THEN EXCLUDED.level_code ELSE public.mistake_items.level_code END,
		    section = CASE WHEN EXCLUDED.section <> '' THEN EXCLUDED.section ELSE public.mistake_items.section END,
		    mondai_type = CASE WHEN EXCLUDED.mondai_type <> '' THEN EXCLUDED.mondai_type ELSE public.mistake_items.mondai_type END,
		    status = 'active',
		    wrong_count = public.mistake_items.wrong_count + 1,
		    consecutive_correct_days = 0,
		    last_wrong_at = EXCLUDED.last_wrong_at,
		    mastered_at = NULL,
		    archived_at = NULL,
		    updated_at = EXCLUDED.updated_at
	`, uuid.New(), userID, string(sourceType), itemKey, string(sourceContext),
		NormalizeLevelCode(levelCode), section, mondaiType, wrongAt)
	return err
}

func (r *mistakesRepository) InsertMondaiAnswerLog(ctx context.Context, in MondaiAnswerLogInput) error {
	at := in.AnsweredAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err := r.q.Exec(ctx, `
		INSERT INTO public.jlpt_mondai_answer_logs (
			id, user_id, source_type, source_context, item_key, level_code,
			section, mondai_type, is_correct, grammar_point_id, kanji_id, kotoba_id, answered_at
		) VALUES (
			$1, $2, $3::public.mistake_source_type, $4::public.mistake_source_context, $5, $6,
			$7::public.jlpt_section, $8::public.jlpt_mondai_type, $9, $10, $11, $12, $13
		)
	`, uuid.New(), in.UserID, string(in.SourceType), string(in.SourceContext), in.ItemKey,
		NormalizeLevelCode(in.LevelCode), string(in.Section), string(in.MondaiType),
		in.IsCorrect, in.GrammarPointID, in.KanjiID, in.KotobaID, at)
	return err
}

func (r *mistakesRepository) GetMistakeCounts(ctx context.Context, userID uuid.UUID) (MistakeCounts, error) {
	var c MistakeCounts
	err := r.q.QueryRow(ctx, `
		SELECT
			COALESCE(COUNT(*) FILTER (WHERE status = 'active'), 0),
			COALESCE(COUNT(*) FILTER (WHERE status = 'mastered'), 0),
			COALESCE(COUNT(*) FILTER (WHERE status = 'archived'), 0)
		FROM public.mistake_items
		WHERE user_id = $1
	`, userID).Scan(&c.Active, &c.Mastered, &c.Archived)
	return c, err
}

func scanMistakeItem(row pgx.Row) (StoredMistakeItem, error) {
	var m StoredMistakeItem
	var st, src, ctxStr string
	var lastDay *time.Time
	err := row.Scan(
		&m.ID, &m.UserID, &src, &m.ItemKey, &ctxStr,
		&m.LevelCode, &m.Section, &m.MondaiType, &st,
		&m.WrongCount, &m.ConsecutiveCorrectDays, &m.LastWrongAt,
		&lastDay, &m.MasteredAt, &m.ArchivedAt, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return m, err
	}
	m.SourceType = MistakeSourceType(src)
	m.SourceContext = MistakeSourceContext(ctxStr)
	m.Status = MistakeStatus(st)
	if lastDay != nil {
		s := lastDay.UTC().Format("2006-01-02")
		m.LastCorrectLocalDay = &s
	}
	return m, nil
}

const mistakeSelectCols = `
	id, user_id, source_type::text, item_key, source_context::text,
	level_code, section, mondai_type, status::text,
	wrong_count, consecutive_correct_days, last_wrong_at,
	last_correct_local_day, mastered_at, archived_at, created_at, updated_at
`

func buildMistakeWhere(userID uuid.UUID, f MistakeFilter, forceActive bool) (string, []any) {
	where := []string{"user_id = $1"}
	args := []any{userID}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if forceActive {
		where = append(where, "status = 'active'")
	} else if st := strings.TrimSpace(f.Status); st != "" {
		where = append(where, "status::text = "+addArg(st))
	}
	if src := strings.TrimSpace(f.SourceType); src != "" {
		where = append(where, "source_type::text = "+addArg(src))
	}
	if lvl := NormalizeLevelCode(f.Level); lvl != "" {
		where = append(where, "level_code = "+addArg(lvl))
	}
	if sec := strings.TrimSpace(f.Section); sec != "" {
		where = append(where, "section = "+addArg(sec))
	}
	if mt := strings.TrimSpace(f.MondaiType); mt != "" {
		where = append(where, "mondai_type = "+addArg(mt))
	}
	return strings.Join(where, " AND "), args
}

func (r *mistakesRepository) ListMistakes(ctx context.Context, userID uuid.UUID, f MistakeFilter) ([]StoredMistakeItem, utils.PaginationMeta, error) {
	whereClause, args := buildMistakeWhere(userID, f, false)

	var total int
	if err := r.q.QueryRow(ctx, `SELECT COUNT(*) FROM public.mistake_items WHERE `+whereClause, args...).Scan(&total); err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	limitClause := ""
	if f.Pagination.Paginated {
		args = append(args, f.Pagination.Limit, f.Pagination.Offset())
		limitClause = fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	}

	rows, err := r.q.Query(ctx, `
		SELECT `+mistakeSelectCols+`
		FROM public.mistake_items
		WHERE `+whereClause+`
		ORDER BY last_wrong_at DESC, id`+limitClause, args...)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	defer rows.Close()

	items := make([]StoredMistakeItem, 0)
	for rows.Next() {
		m, err := scanMistakeItem(rows)
		if err != nil {
			return nil, utils.PaginationMeta{}, err
		}
		items = append(items, m)
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), rows.Err()
}

func (r *mistakesRepository) GetMistake(ctx context.Context, userID, mistakeID uuid.UUID) (StoredMistakeItem, error) {
	row := r.q.QueryRow(ctx, `SELECT `+mistakeSelectCols+` FROM public.mistake_items WHERE id = $1 AND user_id = $2`, mistakeID, userID)
	m, err := scanMistakeItem(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredMistakeItem{}, ErrNotFound
	}
	return m, err
}

func (r *mistakesRepository) UpdateMistakeStatus(ctx context.Context, userID, mistakeID uuid.UUID, status MistakeStatus, archivedAt *time.Time) (StoredMistakeItem, error) {
	row := r.q.QueryRow(ctx, `
		UPDATE public.mistake_items
		SET status = $3::public.mistake_status, archived_at = $4, updated_at = now()
		WHERE id = $1 AND user_id = $2
		RETURNING `+mistakeSelectCols, mistakeID, userID, string(status), archivedAt)
	m, err := scanMistakeItem(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredMistakeItem{}, ErrNotFound
	}
	return m, err
}

func (r *mistakesRepository) ListActiveMistakesForReview(ctx context.Context, userID uuid.UUID, f MistakeFilter, limit int) ([]StoredMistakeItem, int, error) {
	whereClause, args := buildMistakeWhere(userID, f, true)

	var totalActive int
	if err := r.q.QueryRow(ctx, `SELECT COUNT(*) FROM public.mistake_items WHERE `+whereClause, args...).Scan(&totalActive); err != nil {
		return nil, 0, err
	}

	args = append(args, limit)
	rows, err := r.q.Query(ctx, `
		SELECT `+mistakeSelectCols+`
		FROM public.mistake_items
		WHERE `+whereClause+`
		ORDER BY consecutive_correct_days ASC, last_wrong_at DESC, id
		LIMIT $`+fmt.Sprintf("%d", len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]StoredMistakeItem, 0)
	for rows.Next() {
		m, err := scanMistakeItem(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, m)
	}
	return items, totalActive, rows.Err()
}

func (r *mistakesRepository) ApplyMistakeReviewResult(ctx context.Context, mistakeID uuid.UUID, eval MistakeReviewEvaluation) error {
	var lastDay any = nil
	if eval.NewLastCorrectLocalDay != nil {
		lastDay = *eval.NewLastCorrectLocalDay
	}
	_, err := r.q.Exec(ctx, `
		UPDATE public.mistake_items
		SET status = $2::public.mistake_status,
		    consecutive_correct_days = $3,
		    last_correct_local_day = $4::date,
		    mastered_at = $5,
		    wrong_count = $6,
		    last_wrong_at = $7,
		    updated_at = now()
		WHERE id = $1
	`, mistakeID, string(eval.NewStatus), eval.NewConsecutiveCorrectDays, lastDay,
		eval.NewMasteredAt, eval.NewWrongCount, eval.NewLastWrongAt)
	return err
}

func (r *mistakesRepository) GetLessonQuestionLevel(ctx context.Context, questionID uuid.UUID) (string, error) {
	var code string
	err := r.q.QueryRow(ctx, `
		SELECT COALESCE(UPPER(l.code), '')
		FROM public.questions q
		JOIN public.question_sets qs ON qs.id = q.question_set_id
		LEFT JOIN public.lessons ls ON ls.id = qs.lesson_id
		LEFT JOIN public.modules m ON m.id = COALESCE(qs.module_id, ls.module_id)
		LEFT JOIN public.courses c ON c.id = m.course_id
		LEFT JOIN public.levels l ON l.id = c.level_id
		WHERE q.id = $1
	`, questionID).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return code, err
}

func (r *mistakesRepository) lookupMediaURLs(ctx context.Context, storage listening.MediaStorage, ids []*uuid.UUID) map[uuid.UUID]string {
	urls := make(map[uuid.UUID]string)
	if storage == nil {
		return urls
	}
	unique := make([]string, 0, len(ids))
	seen := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		if id == nil || *id == uuid.Nil {
			continue
		}
		if _, ok := seen[*id]; ok {
			continue
		}
		seen[*id] = struct{}{}
		unique = append(unique, id.String())
	}
	if len(unique) == 0 {
		return urls
	}
	rows, err := r.q.Query(ctx, `SELECT id, bucket, object_path FROM public.listening_media WHERE id = ANY($1::uuid[])`, unique)
	if err != nil {
		return urls
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var bucket, path string
		if err := rows.Scan(&id, &bucket, &path); err == nil {
			urls[id] = storage.PublicURL(bucket, path)
		}
	}
	return urls
}

func mediaURLFromMap(urls map[uuid.UUID]string, id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return urls[*id]
}

func (r *mistakesRepository) ResolveSourcePayload(ctx context.Context, item StoredMistakeItem, storage listening.MediaStorage) (ResolvedSourcePayload, bool, error) {
	switch item.SourceType {
	case SourceJLPTQuestion:
		return r.resolveJLPTQuestion(ctx, item.ItemKey, storage)
	case SourceLessonQuestion:
		return r.resolveLessonQuestion(ctx, item.ItemKey)
	case SourceListeningItem:
		return r.resolveListeningItem(ctx, item.ItemKey, storage)
	case SourceReadingQuestion:
		return r.resolveReadingQuestion(ctx, item.ItemKey)
	case SourceGrammarStar:
		return r.resolveGrammarStar(ctx, item.ItemKey)
	default:
		return ResolvedSourcePayload{}, false, nil
	}
}

func (r *mistakesRepository) resolveJLPTQuestion(ctx context.Context, itemKey string, storage listening.MediaStorage) (ResolvedSourcePayload, bool, error) {
	qID, err := uuid.Parse(itemKey)
	if err != nil {
		return ResolvedSourcePayload{}, false, nil
	}
	var promptText, promptHTML, explHTML string
	var narabekaeRaw, optsRaw, scriptRaw []byte
	var correctIdx int16
	var audioID, imageID, sgID *uuid.UUID
	var pkgTitle *string
	err = r.q.QueryRow(ctx, `
		SELECT q.prompt_text, q.prompt_html, q.narabekae_slots, q.options, q.correct_index,
		       q.explanation_html, q.audio_media_id, q.audio_script, q.image_media_id, q.stimulus_group_id,
		       mp.title
		FROM public.jlpt_questions q
		LEFT JOIN public.jlpt_mock_package_questions pq ON pq.question_id = q.id
		LEFT JOIN public.jlpt_mock_packages mp ON mp.id = pq.package_id
		WHERE q.id = $1
	`, qID).Scan(&promptText, &promptHTML, &narabekaeRaw, &optsRaw, &correctIdx,
		&explHTML, &audioID, &scriptRaw, &imageID, &sgID, &pkgTitle)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResolvedSourcePayload{}, false, nil
	}
	if err != nil {
		return ResolvedSourcePayload{}, false, err
	}

	var storedOpts []StoredOption
	if len(optsRaw) > 0 {
		_ = json.Unmarshal(optsRaw, &storedOpts)
	}

	var sgTitle, sgHTML string
	var sgImgID, sgAudioID *uuid.UUID
	var hasSG bool
	if sgID != nil {
		if err := r.q.QueryRow(ctx, `SELECT title, content_html, image_media_id, audio_media_id FROM public.jlpt_stimulus_groups WHERE id = $1`, *sgID).
			Scan(&sgTitle, &sgHTML, &sgImgID, &sgAudioID); err == nil {
			hasSG = true
		}
	}

	mediaIDs := make([]*uuid.UUID, 0, 4+len(storedOpts)*2)
	mediaIDs = append(mediaIDs, audioID, imageID, sgImgID, sgAudioID)
	for i := range storedOpts {
		mediaIDs = append(mediaIDs, storedOpts[i].ImageMediaID, storedOpts[i].AudioMediaID)
	}
	mediaURLs := r.lookupMediaURLs(ctx, storage, mediaIDs)

	out := ResolvedSourcePayload{
		PromptText:      promptText,
		PromptHTML:      promptHTML,
		CorrectIndex:    correctIdx,
		ExplanationHTML: explHTML,
		AudioURL:        mediaURLFromMap(mediaURLs, audioID),
		ImageURL:        mediaURLFromMap(mediaURLs, imageID),
		Options:         make([]MistakeReviewOption, 0, len(storedOpts)),
		AudioScript:     []listening.ScriptTurn{},
	}
	if pkgTitle != nil {
		out.SourceTitle = *pkgTitle
	}
	if len(narabekaeRaw) > 0 && string(narabekaeRaw) != "null" {
		var ns NarabekaeSlots
		if json.Unmarshal(narabekaeRaw, &ns) == nil {
			out.NarabekaeSlots = &ns
		}
	}
	for _, o := range storedOpts {
		out.Options = append(out.Options, MistakeReviewOption{
			Index:    o.Index,
			Label:    o.Label,
			ImageURL: mediaURLFromMap(mediaURLs, o.ImageMediaID),
			AudioURL: mediaURLFromMap(mediaURLs, o.AudioMediaID),
		})
	}
	if len(scriptRaw) > 0 {
		_ = json.Unmarshal(scriptRaw, &out.AudioScript)
	}
	if hasSG {
		out.StimulusTitle = sgTitle
		out.StimulusHTML = sgHTML
		out.StimulusImageURL = mediaURLFromMap(mediaURLs, sgImgID)
		if out.AudioURL == "" {
			out.AudioURL = mediaURLFromMap(mediaURLs, sgAudioID)
		}
	}
	return out, true, nil
}

func (r *mistakesRepository) resolveLessonQuestion(ctx context.Context, itemKey string) (ResolvedSourcePayload, bool, error) {
	qID, err := uuid.Parse(itemKey)
	if err != nil {
		return ResolvedSourcePayload{}, false, nil
	}
	var promptText, setTitle string
	var stimText, expl *string
	err = r.q.QueryRow(ctx, `
		SELECT q.prompt_text, q.stimulus_text, q.explanation, qs.title
		FROM public.questions q
		JOIN public.question_sets qs ON qs.id = q.question_set_id
		WHERE q.id = $1 AND q.question_type = 'multiple_choice'
	`, qID).Scan(&promptText, &stimText, &expl, &setTitle)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResolvedSourcePayload{}, false, nil
	}
	if err != nil {
		return ResolvedSourcePayload{}, false, err
	}

	rows, err := r.q.Query(ctx, `
		SELECT id, label, media_url, is_correct
		FROM public.question_options
		WHERE question_id = $1
		ORDER BY order_index ASC, id ASC
	`, qID)
	if err != nil {
		return ResolvedSourcePayload{}, false, err
	}
	defer rows.Close()

	opts := make([]MistakeReviewOption, 0)
	var correctIdx int16
	idx := 0
	for rows.Next() {
		var oid uuid.UUID
		var label string
		var mediaURL *string
		var isCorrect bool
		if err := rows.Scan(&oid, &label, &mediaURL, &isCorrect); err != nil {
			return ResolvedSourcePayload{}, false, err
		}
		idCopy := oid
		opt := MistakeReviewOption{Index: idx, Label: label, OptionID: &idCopy}
		if mediaURL != nil {
			opt.ImageURL = *mediaURL
		}
		if isCorrect {
			correctIdx = int16(idx)
		}
		opts = append(opts, opt)
		idx++
	}
	out := ResolvedSourcePayload{
		PromptText:   promptText,
		SourceTitle:  setTitle,
		Options:      opts,
		CorrectIndex: correctIdx,
		AudioScript:  []listening.ScriptTurn{},
	}
	if stimText != nil && *stimText != "" {
		out.StimulusHTML = "<p>" + html.EscapeString(*stimText) + "</p>"
	}
	if expl != nil {
		out.ExplanationHTML = *expl
	}
	return out, true, rows.Err()
}

func (r *mistakesRepository) resolveListeningItem(ctx context.Context, itemKey string, storage listening.MediaStorage) (ResolvedSourcePayload, bool, error) {
	itemID, err := uuid.Parse(itemKey)
	if err != nil {
		return ResolvedSourcePayload{}, false, nil
	}
	var promptText, explHTML, setTitle string
	var audioID, imgID *uuid.UUID
	var optsRaw, scriptRaw []byte
	var correctIdx int16
	err = r.q.QueryRow(ctx, `
		SELECT li.prompt_text, li.audio_media_id, li.situation_image_media_id, li.options,
		       li.correct_index, li.explanation_html, li.script, ls.title
		FROM public.listening_items li
		JOIN public.listening_sets ls ON ls.id = li.set_id
		WHERE li.id = $1
	`, itemID).Scan(&promptText, &audioID, &imgID, &optsRaw, &correctIdx, &explHTML, &scriptRaw, &setTitle)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResolvedSourcePayload{}, false, nil
	}
	if err != nil {
		return ResolvedSourcePayload{}, false, err
	}

	var storedOpts []listening.StoredOption
	if len(optsRaw) > 0 {
		_ = json.Unmarshal(optsRaw, &storedOpts)
	}
	mediaIDs := make([]*uuid.UUID, 0, 2+len(storedOpts)*2)
	mediaIDs = append(mediaIDs, audioID, imgID)
	for i := range storedOpts {
		mediaIDs = append(mediaIDs, storedOpts[i].ImageMediaID, storedOpts[i].AudioMediaID)
	}
	mediaURLs := r.lookupMediaURLs(ctx, storage, mediaIDs)

	out := ResolvedSourcePayload{
		PromptText:      promptText,
		SourceTitle:     setTitle,
		AudioURL:        mediaURLFromMap(mediaURLs, audioID),
		ImageURL:        mediaURLFromMap(mediaURLs, imgID),
		CorrectIndex:    correctIdx,
		ExplanationHTML: explHTML,
		Options:         make([]MistakeReviewOption, 0, len(storedOpts)),
		AudioScript:     []listening.ScriptTurn{},
	}
	for _, o := range storedOpts {
		out.Options = append(out.Options, MistakeReviewOption{
			Index:    o.Index,
			Label:    o.Label,
			ImageURL: mediaURLFromMap(mediaURLs, o.ImageMediaID),
			AudioURL: mediaURLFromMap(mediaURLs, o.AudioMediaID),
		})
	}
	if len(scriptRaw) > 0 {
		_ = json.Unmarshal(scriptRaw, &out.AudioScript)
	}
	return out, true, nil
}

func (r *mistakesRepository) resolveReadingQuestion(ctx context.Context, itemKey string) (ResolvedSourcePayload, bool, error) {
	qID, err := uuid.Parse(itemKey)
	if err != nil {
		return ResolvedSourcePayload{}, false, nil
	}
	var promptText, expl, readingTitle, bodyRaw string
	var optsRaw []byte
	var correctIdx int16
	err = r.q.QueryRow(ctx, `
		SELECT rq.prompt_text, rq.options, rq.correct_index, rq.explanation, r.title, r.body_raw
		FROM public.reading_questions rq
		JOIN public.readings r ON r.id = rq.reading_id
		WHERE rq.id = $1
	`, qID).Scan(&promptText, &optsRaw, &correctIdx, &expl, &readingTitle, &bodyRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResolvedSourcePayload{}, false, nil
	}
	if err != nil {
		return ResolvedSourcePayload{}, false, err
	}

	type rqOpt struct {
		Label string `json:"label"`
	}
	var parsedOpts []rqOpt
	if len(optsRaw) > 0 {
		_ = json.Unmarshal(optsRaw, &parsedOpts)
	}
	opts := make([]MistakeReviewOption, len(parsedOpts))
	for i, o := range parsedOpts {
		opts[i] = MistakeReviewOption{Index: i, Label: o.Label}
	}
	return ResolvedSourcePayload{
		PromptText:      promptText,
		SourceTitle:     readingTitle,
		StimulusTitle:   readingTitle,
		StimulusHTML:    "<p>" + strings.ReplaceAll(html.EscapeString(bodyRaw), "\n", "<br>") + "</p>",
		Options:         opts,
		CorrectIndex:    correctIdx,
		ExplanationHTML: expl,
		AudioScript:     []listening.ScriptTurn{},
	}, true, nil
}

func (r *mistakesRepository) resolveGrammarStar(ctx context.Context, itemKey string) (ResolvedSourcePayload, bool, error) {
	gpID, exID, ok := ParseGrammarStarKey(itemKey)
	if !ok {
		return ResolvedSourcePayload{}, false, nil
	}
	var pattern, meaning, japanese, indonesian, highlightText string
	var tokens []string
	err := r.q.QueryRow(ctx, `
		SELECT gp.pattern, gp.meaning_short, ge.japanese, ge.indonesian, ge.highlight_text, ge.tokens
		FROM public.grammar_examples ge
		JOIN public.grammar_points gp ON gp.id = ge.grammar_point_id
		WHERE ge.id = $1 AND ge.grammar_point_id = $2
	`, exID, gpID).Scan(&pattern, &meaning, &japanese, &indonesian, &highlightText, &tokens)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResolvedSourcePayload{}, false, nil
	}
	if err != nil {
		return ResolvedSourcePayload{}, false, err
	}
	win, valid := grammar.ComputeStarWindow(tokens, highlightText)
	if !valid {
		return ResolvedSourcePayload{}, false, nil
	}
	return ResolvedSourcePayload{
		PromptText:     fmt.Sprintf("Susun kalimat untuk pola %s (%s)", pattern, meaning),
		SourceTitle:    pattern,
		Options:        []MistakeReviewOption{},
		ExpectedTokens: win.ExpectedTokens,
		ExplanationHTML: fmt.Sprintf("<p><strong>%s</strong> — %s</p><p>%s</p>",
			japanese, indonesian, meaning),
		AudioScript: []listening.ScriptTurn{},
		GrammarStar: &MistakeGrammarStarPayload{
			GrammarPointID: gpID,
			ExampleID:      exID,
			Pattern:        pattern,
			MeaningShort:   meaning,
			Indonesian:     indonesian,
			Prefix:         win.Prefix,
			Suffix:         win.Suffix,
			StarPosition:   win.StarPosition,
			PoolTokens:     DeterministicShuffleTokens(exID, win.ExpectedTokens),
		},
	}, true, nil
}

// --- Weakness Analysis & SRS Recommendations ---

func (r *mistakesRepository) GetMondaiAccuracyCounts(ctx context.Context, userID uuid.UUID, levelCode string) ([]MondaiRawCount, error) {
	args := []any{userID}
	where := "user_id = $1"
	if lvl := NormalizeLevelCode(levelCode); lvl != "" {
		args = append(args, lvl)
		where += " AND level_code = $2"
	}
	rows, err := r.q.Query(ctx, `
		SELECT section::text, mondai_type::text,
		       COUNT(*)::int AS total_answers,
		       COUNT(*) FILTER (WHERE is_correct)::int AS correct_answers
		FROM public.jlpt_mondai_answer_logs
		WHERE `+where+`
		GROUP BY section, mondai_type
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MondaiRawCount, 0)
	for rows.Next() {
		var c MondaiRawCount
		var sec, mt string
		if err := rows.Scan(&sec, &mt, &c.TotalAnswers, &c.CorrectAnswers); err != nil {
			return nil, err
		}
		c.Section = Section(sec)
		c.MondaiType = MondaiType(mt)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *mistakesRepository) GetWeaknessRecommendations(ctx context.Context, userID uuid.UUID, levelCode string) ([]WeaknessRecommendation, error) {
	lvl := NormalizeLevelCode(levelCode)
	recs := make([]WeaknessRecommendation, 0)

	// 1. Linked Grammar Points (from wrong mondai logs)
	{
		args := []any{userID}
		lvlFilter := ""
		if lvl != "" {
			args = append(args, lvl)
			lvlFilter = " AND UPPER(l.code) = $2"
		}
		rows, err := r.q.Query(ctx, `
			SELECT gp.id, gp.pattern, gp.meaning_short, UPPER(l.code),
			       COUNT(*)::int AS wrong_cnt,
			       gt.id AS topic_id, gt.title AS topic_title,
			       EXISTS(
			           SELECT 1 FROM public.srs_enrollments se
			           WHERE se.user_id = $1 AND se.source_type = 'grammar_topic' AND se.source_id = gt.id
			       ) AS srs_enrolled
			FROM public.jlpt_mondai_answer_logs log
			JOIN public.grammar_points gp ON gp.id = log.grammar_point_id
			JOIN public.grammar_topics gt ON gt.id = gp.topic_id
			JOIN public.levels l ON l.id = gp.level_id
			WHERE log.user_id = $1 AND log.is_correct = false AND log.grammar_point_id IS NOT NULL`+lvlFilter+`
			GROUP BY gp.id, gp.pattern, gp.meaning_short, l.code, gt.id, gt.title
			ORDER BY wrong_cnt DESC
			LIMIT 8
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rec WeaknessRecommendation
			rec.MaterialType = "grammar_point"
			rec.SRSSourceType = "grammar_topic"
			if err := rows.Scan(&rec.MaterialID, &rec.Title, &rec.Subtitle, &rec.Level,
				&rec.WrongCount, &rec.SRSSourceID, &rec.SRSSourceTitle, &rec.SRSEnrolled); err != nil {
				rows.Close()
				return nil, err
			}
			recs = append(recs, rec)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	// 2. Linked Kanji (resolve deterministic 20-kanji set via kanji.DeterministicSetID)
	{
		args := []any{userID}
		lvlFilter := ""
		if lvl != "" {
			args = append(args, lvl)
			lvlFilter = " AND UPPER(l.code) = $2"
		}
		rows, err := r.q.Query(ctx, `
			WITH ranked_kanji AS (
				SELECT id, level_id, character, meanings_id,
				       ((ROW_NUMBER() OVER (PARTITION BY level_id ORDER BY order_index ASC, id ASC) - 1) / 20 + 1)::int AS set_num
				FROM public.kanji
				WHERE is_published = true
			)
			SELECT rk.id, rk.character, COALESCE(array_to_string(rk.meanings_id, ', '), ''), UPPER(l.code),
			       rk.level_id, rk.set_num, COUNT(*)::int AS wrong_cnt
			FROM public.jlpt_mondai_answer_logs log
			JOIN ranked_kanji rk ON rk.id = log.kanji_id
			JOIN public.levels l ON l.id = rk.level_id
			WHERE log.user_id = $1 AND log.is_correct = false AND log.kanji_id IS NOT NULL`+lvlFilter+`
			GROUP BY rk.id, rk.character, rk.meanings_id, l.code, rk.level_id, rk.set_num
			ORDER BY wrong_cnt DESC
			LIMIT 8
		`, args...)
		if err != nil {
			return nil, err
		}
		type kanjiRow struct {
			rec     WeaknessRecommendation
			levelID uuid.UUID
			setNum  int
		}
		kRows := make([]kanjiRow, 0)
		for rows.Next() {
			var kr kanjiRow
			kr.rec.MaterialType = "kanji"
			kr.rec.SRSSourceType = "kanji_set"
			if err := rows.Scan(&kr.rec.MaterialID, &kr.rec.Title, &kr.rec.Subtitle, &kr.rec.Level,
				&kr.levelID, &kr.setNum, &kr.rec.WrongCount); err != nil {
				rows.Close()
				return nil, err
			}
			kr.rec.SRSSourceID = kanji.DeterministicSetID(kr.levelID, kr.setNum)
			kr.rec.SRSSourceTitle = fmt.Sprintf("Kanji %s — Set %d", kr.rec.Level, kr.setNum)
			kRows = append(kRows, kr)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()

		if len(kRows) > 0 {
			setIDs := make([]string, 0, len(kRows))
			seenSet := make(map[uuid.UUID]struct{}, len(kRows))
			for _, kr := range kRows {
				if _, ok := seenSet[kr.rec.SRSSourceID]; !ok {
					seenSet[kr.rec.SRSSourceID] = struct{}{}
					setIDs = append(setIDs, kr.rec.SRSSourceID.String())
				}
			}
			enrolledSet := make(map[uuid.UUID]bool, len(setIDs))
			enrollRows, err := r.q.Query(ctx, `
				SELECT source_id FROM public.srs_enrollments
				WHERE user_id = $1 AND source_type = 'kanji_set' AND source_id = ANY($2::uuid[])
			`, userID, setIDs)
			if err != nil {
				return nil, err
			}
			for enrollRows.Next() {
				var sid uuid.UUID
				if err := enrollRows.Scan(&sid); err != nil {
					enrollRows.Close()
					return nil, err
				}
				enrolledSet[sid] = true
			}
			if err := enrollRows.Err(); err != nil {
				enrollRows.Close()
				return nil, err
			}
			enrollRows.Close()

			for _, kr := range kRows {
				kr.rec.SRSEnrolled = enrolledSet[kr.rec.SRSSourceID]
				recs = append(recs, kr.rec)
			}
		}
	}

	// 3. Linked Kotoba Vocabularies
	{
		args := []any{userID}
		lvlFilter := ""
		if lvl != "" {
			args = append(args, lvl)
			lvlFilter = " AND UPPER(l.code) = $2"
		}
		rows, err := r.q.Query(ctx, `
			SELECT kv.id, COALESCE(NULLIF(kv.kanji, ''), kv.hiragana), kv.translation, UPPER(l.code),
			       COUNT(*)::int AS wrong_cnt,
			       kt.id AS topic_id, kt.title AS topic_title,
			       EXISTS(
			           SELECT 1 FROM public.srs_enrollments se
			           WHERE se.user_id = $1 AND se.source_type = 'kotoba_topic' AND se.source_id = kt.id
			       ) AS srs_enrolled
			FROM public.jlpt_mondai_answer_logs log
			JOIN public.kotoba_vocabularies kv ON kv.id = log.kotoba_id
			JOIN public.kotoba_topics kt ON kt.id = kv.topic_id
			JOIN public.levels l ON l.id = kt.level_id
			WHERE log.user_id = $1 AND log.is_correct = false AND log.kotoba_id IS NOT NULL`+lvlFilter+`
			GROUP BY kv.id, kv.kanji, kv.hiragana, kv.translation, l.code, kt.id, kt.title
			ORDER BY wrong_cnt DESC
			LIMIT 8
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rec WeaknessRecommendation
			rec.MaterialType = "kotoba"
			rec.SRSSourceType = "kotoba_topic"
			if err := rows.Scan(&rec.MaterialID, &rec.Title, &rec.Subtitle, &rec.Level,
				&rec.WrongCount, &rec.SRSSourceID, &rec.SRSSourceTitle, &rec.SRSEnrolled); err != nil {
				rows.Close()
				return nil, err
			}
			recs = append(recs, rec)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	return recs, nil
}
