package jlpt

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type PlacementRepository interface {
	UseTx(tx pgx.Tx) PlacementRepository
	GetUserPlacementProfile(ctx context.Context, userID uuid.UUID) (UserPlacementProfile, error)
	UpdateUserPlacementResult(ctx context.Context, userID uuid.UUID, level string, completedAt time.Time) error
	DismissPlacementOnboarding(ctx context.Context, userID uuid.UUID, dismissedAt time.Time) error
	GetAvailablePlacementStages(ctx context.Context) ([]PlacementStage, error)
	ListPlacementPoolByStage(ctx context.Context, stage PlacementStage) ([]StoredQuestion, error)
	GetInProgressPlacementAttempt(ctx context.Context, userID uuid.UUID) (StoredPlacementAttempt, bool, error)
	GetLatestCompletedPlacementAttempt(ctx context.Context, userID uuid.UUID) (StoredPlacementAttempt, bool, error)
	CreatePlacementAttempt(ctx context.Context, att StoredPlacementAttempt, firstStage StoredPlacementStageAttempt) error
	GetPlacementAttempt(ctx context.Context, attemptID, userID uuid.UUID) (StoredPlacementAttempt, error)
	GetPlacementStageAttempts(ctx context.Context, attemptID uuid.UUID) ([]StoredPlacementStageAttempt, error)
	CreatePlacementStageAttempt(ctx context.Context, stage StoredPlacementStageAttempt) error
	UpdatePlacementStageResult(ctx context.Context, stageAttemptID uuid.UUID, status PlacementStageStatus, totalQ, correctCnt int, accuracyPct float64, submittedAt time.Time) error
	UpdatePlacementAttemptProgress(ctx context.Context, attemptID uuid.UUID, currentStage PlacementStage, highestPassed *PlacementStage) error
	CompletePlacementAttempt(ctx context.Context, attemptID uuid.UUID, highestPassed *PlacementStage, currentLevel, recommendedLevel string, breakdown []PlacementSkillStat, completedAt time.Time) error
	AbandonPlacementAttempt(ctx context.Context, attemptID uuid.UUID) error
	UpsertPlacementAnswer(ctx context.Context, ans StoredPlacementAnswer) error
	GetPlacementAnswers(ctx context.Context, attemptID uuid.UUID) ([]StoredPlacementAnswer, error)
	FindRecommendedCourseByLevel(ctx context.Context, levelCode string) (*PlacementCourseRecommendation, error)
}

type placementRepository struct {
	q db.Querier
}

func NewPlacementRepository(q db.Querier) PlacementRepository {
	return &placementRepository{q: q}
}

func (r *placementRepository) UseTx(tx pgx.Tx) PlacementRepository {
	return &placementRepository{q: tx}
}

func (r *placementRepository) GetUserPlacementProfile(ctx context.Context, userID uuid.UUID) (UserPlacementProfile, error) {
	var p UserPlacementProfile
	err := r.q.QueryRow(ctx, `
		SELECT placement_level, placement_completed_at, placement_onboarding_dismissed_at
		FROM public.users
		WHERE id = $1
	`, userID).Scan(&p.PlacementLevel, &p.PlacementCompletedAt, &p.OnboardingDismissedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return UserPlacementProfile{}, ErrNotFound
	}
	return p, err
}

func (r *placementRepository) UpdateUserPlacementResult(ctx context.Context, userID uuid.UUID, level string, completedAt time.Time) error {
	_, err := r.q.Exec(ctx, `
		UPDATE public.users
		SET placement_level = $2, placement_completed_at = $3, updated_at = now()
		WHERE id = $1
	`, userID, level, completedAt)
	return err
}

func (r *placementRepository) DismissPlacementOnboarding(ctx context.Context, userID uuid.UUID, dismissedAt time.Time) error {
	_, err := r.q.Exec(ctx, `
		UPDATE public.users
		SET placement_onboarding_dismissed_at = $2, updated_at = now()
		WHERE id = $1
	`, userID, dismissedAt)
	return err
}

func (r *placementRepository) GetAvailablePlacementStages(ctx context.Context) ([]PlacementStage, error) {
	rows, err := r.q.Query(ctx, `
		SELECT DISTINCT COALESCE(q.placement_stage::text, UPPER(l.code))
		FROM public.jlpt_questions q
		LEFT JOIN public.levels l ON l.id = q.level_id
		WHERE q.usage = 'placement' AND q.is_active = true
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	present := make(map[PlacementStage]bool)
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, err
		}
		st := PlacementStage(code)
		if st.Valid() {
			present[st] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]PlacementStage, 0, len(OrderedPlacementStages))
	for _, st := range OrderedPlacementStages {
		if present[st] {
			out = append(out, st)
		}
	}
	return out, nil
}

func (r *placementRepository) ListPlacementPoolByStage(ctx context.Context, stage PlacementStage) ([]StoredQuestion, error) {
	var rows pgx.Rows
	var err error
	if stage == StageKana {
		rows, err = r.q.Query(ctx, `
			SELECT `+questionSelectColumns+questionFromJoins+`
			WHERE q.usage = 'placement' AND q.is_active = true AND q.placement_stage = 'kana'
			ORDER BY q.created_at ASC, q.id ASC
		`)
	} else {
		rows, err = r.q.Query(ctx, `
			SELECT `+questionSelectColumns+questionFromJoins+`
			WHERE q.usage = 'placement' AND q.is_active = true
			  AND (q.placement_stage::text = $1 OR (q.placement_stage IS NULL AND UPPER(l.code) = $1))
			ORDER BY q.created_at ASC, q.id ASC
		`, string(stage))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]StoredQuestion, 0)
	for rows.Next() {
		q, err := scanQuestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func scanPlacementAttempt(row pgx.Row) (StoredPlacementAttempt, error) {
	var a StoredPlacementAttempt
	var statusStr, curStage string
	var highest *string
	var breakdownRaw []byte
	err := row.Scan(
		&a.ID, &a.UserID, &statusStr, &curStage, &highest,
		&a.CurrentLevel, &a.RecommendedLevel, &breakdownRaw, &a.StartedAt, &a.CompletedAt,
	)
	if err != nil {
		return a, err
	}
	a.Status = PlacementAttemptStatus(statusStr)
	a.CurrentStage = PlacementStage(curStage)
	if highest != nil {
		st := PlacementStage(*highest)
		a.HighestPassedStage = &st
	}
	if len(breakdownRaw) > 0 {
		_ = json.Unmarshal(breakdownRaw, &a.SkillBreakdown)
	}
	if a.SkillBreakdown == nil {
		a.SkillBreakdown = []PlacementSkillStat{}
	}
	return a, nil
}

const placementAttemptCols = `
	id, user_id, status::text, current_stage::text, highest_passed_stage::text,
	current_level, recommended_level, skill_breakdown, started_at, completed_at
`

func (r *placementRepository) GetInProgressPlacementAttempt(ctx context.Context, userID uuid.UUID) (StoredPlacementAttempt, bool, error) {
	row := r.q.QueryRow(ctx, `
		SELECT `+placementAttemptCols+`
		FROM public.jlpt_placement_attempts
		WHERE user_id = $1 AND status = 'in_progress'
		ORDER BY started_at DESC
		LIMIT 1
	`, userID)
	a, err := scanPlacementAttempt(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredPlacementAttempt{}, false, nil
	}
	if err != nil {
		return StoredPlacementAttempt{}, false, err
	}
	return a, true, nil
}

func (r *placementRepository) GetLatestCompletedPlacementAttempt(ctx context.Context, userID uuid.UUID) (StoredPlacementAttempt, bool, error) {
	row := r.q.QueryRow(ctx, `
		SELECT `+placementAttemptCols+`
		FROM public.jlpt_placement_attempts
		WHERE user_id = $1 AND status = 'completed'
		ORDER BY completed_at DESC NULLS LAST
		LIMIT 1
	`, userID)
	a, err := scanPlacementAttempt(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredPlacementAttempt{}, false, nil
	}
	if err != nil {
		return StoredPlacementAttempt{}, false, err
	}
	return a, true, nil
}

func (r *placementRepository) CreatePlacementAttempt(ctx context.Context, att StoredPlacementAttempt, firstStage StoredPlacementStageAttempt) error {
	if _, err := r.q.Exec(ctx, `
		INSERT INTO public.jlpt_placement_attempts (id, user_id, status, current_stage, started_at)
		VALUES ($1, $2, $3::public.jlpt_placement_status, $4::public.jlpt_placement_stage, $5)
	`, att.ID, att.UserID, string(att.Status), string(att.CurrentStage), att.StartedAt); err != nil {
		return err
	}
	return r.CreatePlacementStageAttempt(ctx, firstStage)
}

func (r *placementRepository) GetPlacementAttempt(ctx context.Context, attemptID, userID uuid.UUID) (StoredPlacementAttempt, error) {
	row := r.q.QueryRow(ctx, `
		SELECT `+placementAttemptCols+`
		FROM public.jlpt_placement_attempts
		WHERE id = $1 AND user_id = $2
	`, attemptID, userID)
	a, err := scanPlacementAttempt(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredPlacementAttempt{}, ErrNotFound
	}
	return a, err
}

func (r *placementRepository) GetPlacementStageAttempts(ctx context.Context, attemptID uuid.UUID) ([]StoredPlacementStageAttempt, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id, attempt_id, stage_code::text, stage_order, question_ids,
		       status::text, total_questions, correct_count, accuracy_pct, started_at, submitted_at
		FROM public.jlpt_placement_stage_attempts
		WHERE attempt_id = $1
		ORDER BY stage_order ASC
	`, attemptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]StoredPlacementStageAttempt, 0)
	for rows.Next() {
		var s StoredPlacementStageAttempt
		var code, st string
		if err := rows.Scan(
			&s.ID, &s.AttemptID, &code, &s.StageOrder, &s.QuestionIDs,
			&st, &s.TotalQuestions, &s.CorrectCount, &s.AccuracyPct, &s.StartedAt, &s.SubmittedAt,
		); err != nil {
			return nil, err
		}
		s.StageCode = PlacementStage(code)
		s.Status = PlacementStageStatus(st)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *placementRepository) CreatePlacementStageAttempt(ctx context.Context, stage StoredPlacementStageAttempt) error {
	_, err := r.q.Exec(ctx, `
		INSERT INTO public.jlpt_placement_stage_attempts (
			id, attempt_id, stage_code, stage_order, question_ids, status, total_questions, started_at
		) VALUES ($1, $2, $3::public.jlpt_placement_stage, $4, $5, $6::public.jlpt_placement_stage_status, $7, $8)
	`, stage.ID, stage.AttemptID, string(stage.StageCode), stage.StageOrder, stage.QuestionIDs,
		string(stage.Status), stage.TotalQuestions, stage.StartedAt)
	return err
}

func (r *placementRepository) UpdatePlacementStageResult(ctx context.Context, stageAttemptID uuid.UUID, status PlacementStageStatus, totalQ, correctCnt int, accuracyPct float64, submittedAt time.Time) error {
	_, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_placement_stage_attempts
		SET status = $2::public.jlpt_placement_stage_status,
		    total_questions = $3,
		    correct_count = $4,
		    accuracy_pct = $5,
		    submitted_at = $6
		WHERE id = $1
	`, stageAttemptID, string(status), totalQ, correctCnt, accuracyPct, submittedAt)
	return err
}

func (r *placementRepository) UpdatePlacementAttemptProgress(ctx context.Context, attemptID uuid.UUID, currentStage PlacementStage, highestPassed *PlacementStage) error {
	var hp any = nil
	if highestPassed != nil {
		hp = string(*highestPassed)
	}
	_, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_placement_attempts
		SET current_stage = $2::public.jlpt_placement_stage,
		    highest_passed_stage = $3::public.jlpt_placement_stage,
		    updated_at = now()
		WHERE id = $1
	`, attemptID, string(currentStage), hp)
	return err
}

func (r *placementRepository) CompletePlacementAttempt(ctx context.Context, attemptID uuid.UUID, highestPassed *PlacementStage, currentLevel, recommendedLevel string, breakdown []PlacementSkillStat, completedAt time.Time) error {
	var hp any = nil
	if highestPassed != nil {
		hp = string(*highestPassed)
	}
	raw, _ := json.Marshal(breakdown)
	_, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_placement_attempts
		SET status = 'completed',
		    highest_passed_stage = $2::public.jlpt_placement_stage,
		    current_level = $3,
		    recommended_level = $4,
		    skill_breakdown = $5::jsonb,
		    completed_at = $6,
		    updated_at = now()
		WHERE id = $1
	`, attemptID, hp, currentLevel, recommendedLevel, raw, completedAt)
	return err
}

func (r *placementRepository) AbandonPlacementAttempt(ctx context.Context, attemptID uuid.UUID) error {
	_, err := r.q.Exec(ctx, `
		UPDATE public.jlpt_placement_attempts
		SET status = 'abandoned', updated_at = now()
		WHERE id = $1 AND status = 'in_progress'
	`, attemptID)
	return err
}

func (r *placementRepository) UpsertPlacementAnswer(ctx context.Context, ans StoredPlacementAnswer) error {
	_, err := r.q.Exec(ctx, `
		INSERT INTO public.jlpt_placement_answers (
			id, attempt_id, stage_attempt_id, question_id, selected_index, is_correct, answered_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (attempt_id, question_id) DO UPDATE
		SET selected_index = EXCLUDED.selected_index,
		    is_correct = EXCLUDED.is_correct,
		    answered_at = EXCLUDED.answered_at
	`, uuid.New(), ans.AttemptID, ans.StageAttemptID, ans.QuestionID, ans.SelectedIndex, ans.IsCorrect, ans.AnsweredAt)
	return err
}

func (r *placementRepository) GetPlacementAnswers(ctx context.Context, attemptID uuid.UUID) ([]StoredPlacementAnswer, error) {
	rows, err := r.q.Query(ctx, `
		SELECT attempt_id, stage_attempt_id, question_id, selected_index, is_correct, answered_at
		FROM public.jlpt_placement_answers
		WHERE attempt_id = $1
	`, attemptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]StoredPlacementAnswer, 0)
	for rows.Next() {
		var a StoredPlacementAnswer
		if err := rows.Scan(&a.AttemptID, &a.StageAttemptID, &a.QuestionID, &a.SelectedIndex, &a.IsCorrect, &a.AnsweredAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *placementRepository) FindRecommendedCourseByLevel(ctx context.Context, levelCode string) (*PlacementCourseRecommendation, error) {
	var rec PlacementCourseRecommendation
	err := r.q.QueryRow(ctx, `
		SELECT c.id, c.slug, c.title, UPPER(l.code)
		FROM public.courses c
		JOIN public.levels l ON l.id = c.level_id
		WHERE UPPER(l.code) = $1 AND c.is_published = true
		ORDER BY c.created_at ASC
		LIMIT 1
	`, NormalizeLevelCode(levelCode)).Scan(&rec.CourseID, &rec.Slug, &rec.Title, &rec.LevelCode)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}
