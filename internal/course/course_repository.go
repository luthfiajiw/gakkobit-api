package course

import (
	"context"
	"errors"

	"nihon-no-hikari-api/internal/course/model"
	"nihon-no-hikari-api/pkg/contenthtml"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	ContentRepository
	PricingRepository
	UseTx(pgx.Tx) Repository
	List(ctx context.Context) ([]model.Course, error)
	GetCourseDetail(ctx context.Context, courseID, userID uuid.UUID) (*model.CourseDetail, error)
	ListLessons(ctx context.Context, courseID, userID uuid.UUID) ([]model.ModuleLesson, error)
	GetLessonDetail(ctx context.Context, lessonID uuid.UUID) (*model.LessonDetail, error)
	UpsertModuleProgress(ctx context.Context, courseID, moduleID, userID uuid.UUID, req model.UpsertModuleProgressRequest) (*model.ModuleProgress, error)
	UpsertLessonProgress(ctx context.Context, lessonID, userID uuid.UUID, req model.UpsertLessonProgressRequest) (*model.LessonProgress, error)
}

type dbRepository struct {
	q db.Querier
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &dbRepository{q: pool}
}

// UseTx only binds queries; begin, commit and rollback belong to pkg/db.
func (r *dbRepository) UseTx(tx pgx.Tx) Repository {
	return &dbRepository{q: tx}
}

func (r *dbRepository) allModuleLessonsCompleted(ctx context.Context, moduleID, userID uuid.UUID) (bool, error) {
	const query = `
		SELECT NOT EXISTS (
			SELECT 1
			FROM lessons ls
			LEFT JOIN user_lesson_progress ulp
				ON ulp.lesson_id = ls.id
				AND ulp.user_id = $2
			WHERE ls.module_id = $1
				AND ls.is_published = true
				AND COALESCE(ulp.status::text, '') <> 'completed'
		)
	`
	var completed bool
	if err := r.q.QueryRow(ctx, query, moduleID, userID).Scan(&completed); err != nil {
		return false, err
	}
	return completed, nil
}

func (r *dbRepository) moduleHasActiveExam(ctx context.Context, moduleID uuid.UUID) (bool, error) {
	var hasExam bool
	if err := r.q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM question_sets WHERE module_id=$1 AND kind='final_exam' AND is_published = true AND archived_at IS NULL)`, moduleID).Scan(&hasExam); err != nil {
		return false, err
	}
	return hasExam, nil
}

func (r *dbRepository) UpsertLessonProgress(ctx context.Context, lessonID, userID uuid.UUID, req model.UpsertLessonProgressRequest) (*model.LessonProgress, error) {
	if req.Status != nil && *req.Status == model.StatusCompleted {
		var hasQuiz bool
		if err := r.q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM question_sets WHERE lesson_id=$1 AND kind='practice' AND is_published AND archived_at IS NULL)`, lessonID).Scan(&hasQuiz); err != nil {
			return nil, err
		}
		if hasQuiz {
			return nil, utils.ErrLessonCompletionRequiresQuiz
		}
	}
	const prerequisiteQuery = `
		SELECT
			ls.module_id,
			NOT EXISTS (
				SELECT 1
				FROM module_prerequisites mp
				LEFT JOIN user_module_progress prerequisite_progress
					ON prerequisite_progress.module_id = mp.required_module_id
					AND prerequisite_progress.user_id = $2
				WHERE mp.module_id = ls.module_id
					AND COALESCE(prerequisite_progress.status::text, '') <> 'completed'
			),
			NOT EXISTS (
				SELECT 1
				FROM lesson_prerequisites lp
				LEFT JOIN user_lesson_progress prerequisite_progress
					ON prerequisite_progress.lesson_id = lp.required_lesson_id
					AND prerequisite_progress.user_id = $2
				WHERE lp.lesson_id = ls.id
					AND COALESCE(prerequisite_progress.status::text, '') <> 'completed'
			)
		FROM lessons ls
		JOIN modules m ON m.id = ls.module_id
		JOIN courses c ON c.id = m.course_id
		JOIN levels l ON l.id = c.level_id
		WHERE ls.id = $1
			AND l.is_active = true
			AND ls.is_published = true
			AND m.is_published = true
			AND c.is_published = true
	`

	var moduleID uuid.UUID
	var modulePrerequisitesCompleted, lessonPrerequisitesCompleted bool
	if err := r.q.QueryRow(ctx, prerequisiteQuery, lessonID, userID).Scan(&moduleID, &modulePrerequisitesCompleted, &lessonPrerequisitesCompleted); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, utils.ErrLessonNotFound
		}
		return nil, err
	}
	if !modulePrerequisitesCompleted {
		return nil, utils.ErrModulePrerequisiteNotCompleted
	}
	if !lessonPrerequisitesCompleted {
		return nil, utils.ErrLessonPrerequisiteNotCompleted
	}

	const query = `
		INSERT INTO user_lesson_progress AS progress (
			user_id, lesson_id, status, completed_at, updated_at
		)
		SELECT
			$1,
			ls.id,
			$3::progress_status,
			CASE WHEN $3::progress_status = 'completed' THEN now() END,
			now()
		FROM lessons ls
		JOIN modules m ON m.id = ls.module_id
		JOIN courses c ON c.id = m.course_id
		JOIN levels l ON l.id = c.level_id
		WHERE ls.id = $2
			AND l.is_active = true
			AND ls.is_published = true
			AND m.is_published = true
			AND c.is_published = true
		ON CONFLICT (user_id, lesson_id) DO UPDATE SET
			status = CASE
				WHEN progress.status = 'completed' THEN progress.status
				ELSE $3::progress_status
			END,
			completed_at = CASE
				WHEN progress.status = 'completed' THEN progress.completed_at
				WHEN $3::progress_status = 'completed' THEN COALESCE(progress.completed_at, now())
				ELSE NULL
			END,
			updated_at = now()
		RETURNING user_id, lesson_id, status, completed_at, updated_at
	`

	var progress model.LessonProgress
	err := r.q.QueryRow(ctx, query, userID, lessonID, req.Status).Scan(
		&progress.UserID,
		&progress.LessonID,
		&progress.Status,
		&progress.CompletedAt,
		&progress.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, utils.ErrLessonNotFound
	}
	if err != nil {
		return nil, err
	}

	allLessonsCompleted, err := r.allModuleLessonsCompleted(ctx, moduleID, userID)
	if err != nil {
		return nil, err
	}
	desiredModuleStatus := model.StatusInProgress
	if allLessonsCompleted {
		hasExam, err := r.moduleHasActiveExam(ctx, moduleID)
		if err != nil {
			return nil, err
		}
		if !hasExam {
			desiredModuleStatus = model.StatusCompleted
		}
	}

	const moduleProgressQuery = `
		INSERT INTO user_module_progress AS p (user_id, module_id, status, unlocked_at, completed_at, updated_at)
		VALUES ($1, $2, $3::progress_status, now(), CASE WHEN $3::progress_status = 'completed' THEN now() END, now())
		ON CONFLICT (user_id, module_id) DO UPDATE SET
			status = CASE WHEN p.status = 'completed' THEN p.status ELSE EXCLUDED.status END,
			unlocked_at = COALESCE(p.unlocked_at, now()),
			completed_at = CASE
				WHEN p.status = 'completed' THEN p.completed_at
				WHEN EXCLUDED.status = 'completed' THEN COALESCE(p.completed_at, now())
				ELSE NULL
			END,
			updated_at = now()
		RETURNING status
	`
	var moduleStatus model.Status
	if err := r.q.QueryRow(ctx, moduleProgressQuery, userID, moduleID, desiredModuleStatus).Scan(&moduleStatus); err != nil {
		return nil, err
	}

	progress.ModuleID = moduleID
	progress.ModuleStatus = moduleStatus
	return &progress, nil
}

func (r *dbRepository) UpsertModuleProgress(ctx context.Context, courseID, moduleID, userID uuid.UUID, req model.UpsertModuleProgressRequest) (*model.ModuleProgress, error) {
	if (req.Status != nil && *req.Status == model.StatusCompleted) || req.BestScore != nil {
		hasExam, err := r.moduleHasActiveExam(ctx, moduleID)
		if err != nil {
			return nil, err
		}
		if hasExam {
			return nil, utils.ErrModuleCompletionRequiresExam
		}
	}
	if req.Status != nil {
		const prerequisiteQuery = `
			SELECT NOT EXISTS (
				SELECT 1
				FROM module_prerequisites mp
				LEFT JOIN user_module_progress prerequisite_progress
					ON prerequisite_progress.module_id = mp.required_module_id
					AND prerequisite_progress.user_id = $3
				WHERE mp.module_id = m.id
					AND COALESCE(prerequisite_progress.status::text, '') <> 'completed'
			)
			FROM modules m
			JOIN courses c ON c.id = m.course_id
			JOIN levels l ON l.id = c.level_id
			WHERE m.id = $2
				AND c.id = $1
				AND l.is_active = true
				AND m.is_published = true
				AND c.is_published = true
		`

		var prerequisitesCompleted bool
		if err := r.q.QueryRow(ctx, prerequisiteQuery, courseID, moduleID, userID).Scan(&prerequisitesCompleted); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, utils.ErrModuleNotFound
			}
			return nil, err
		}
		if !prerequisitesCompleted {
			return nil, utils.ErrModulePrerequisiteNotCompleted
		}

		if *req.Status == model.StatusCompleted {
			allLessonsCompleted, err := r.allModuleLessonsCompleted(ctx, moduleID, userID)
			if err != nil {
				return nil, err
			}
			if !allLessonsCompleted {
				return nil, utils.ErrModuleLessonsNotCompleted
			}
		}
	}

	const query = `
		INSERT INTO user_module_progress AS progress (
			user_id, module_id, status, best_score, unlocked_at, completed_at, updated_at
		)
		SELECT
			$1,
			m.id,
			COALESCE($4::progress_status, 'locked'::progress_status),
			$5::smallint,
			CASE WHEN COALESCE($4::progress_status, 'locked'::progress_status) <> 'locked' THEN now() END,
			CASE WHEN $4::progress_status = 'completed' THEN now() END,
			now()
		FROM modules m
		JOIN courses c ON c.id = m.course_id
		JOIN levels l ON l.id = c.level_id
		WHERE m.id = $2
			AND c.id = $3
			AND l.is_active = true
			AND m.is_published = true
			AND c.is_published = true
		ON CONFLICT (user_id, module_id) DO UPDATE SET
			status = CASE WHEN progress.status = 'completed' THEN progress.status ELSE COALESCE($4::progress_status, progress.status) END,
			best_score = COALESCE($5::smallint, progress.best_score),
			unlocked_at = CASE
				WHEN COALESCE($4::progress_status, progress.status) <> 'locked'
					THEN COALESCE(progress.unlocked_at, now())
				ELSE progress.unlocked_at
			END,
			completed_at = CASE
				WHEN progress.status = 'completed' THEN progress.completed_at
				WHEN COALESCE($4::progress_status, progress.status) = 'completed'
					THEN COALESCE(progress.completed_at, now())
				WHEN $4::progress_status IS NOT NULL THEN NULL
				ELSE progress.completed_at
			END,
			updated_at = now()
		RETURNING user_id, module_id, status, best_score, unlocked_at, completed_at, updated_at
	`

	var progress model.ModuleProgress
	err := r.q.QueryRow(ctx, query, userID, moduleID, courseID, req.Status, req.BestScore).Scan(
		&progress.UserID,
		&progress.ModuleID,
		&progress.Status,
		&progress.BestScore,
		&progress.UnlockedAt,
		&progress.CompletedAt,
		&progress.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, utils.ErrModuleNotFound
	}
	if err != nil {
		return nil, err
	}

	return &progress, nil
}

func (r *dbRepository) GetCourseDetail(ctx context.Context, courseID, userID uuid.UUID) (*model.CourseDetail, error) {
	const query = `
		SELECT
			c.id,
			c.slug,
			c.title,
			c.description,
			c.thumbnail_url,
			COALESCE((
				SELECT SUM(m.estimated_minutes)::integer
				FROM modules m
				WHERE m.course_id = c.id
					AND m.is_published = true
			), 0),
			(
				SELECT COUNT(*)::integer
				FROM modules m
				JOIN lessons ls ON ls.module_id = m.id
				WHERE m.course_id = c.id
					AND m.is_published = true
					AND ls.is_published = true
			),
			l.id,
			l.code,
			l.name
		FROM courses c
		JOIN levels l ON l.id = c.level_id
		WHERE c.id = $1 AND c.is_published = true AND l.is_active = true
	`

	var course model.CourseDetail
	if err := r.q.QueryRow(ctx, query, courseID).Scan(
		&course.ID,
		&course.Slug,
		&course.Title,
		&course.Description,
		&course.ThumbnailUrl,
		&course.TotalMinutes,
		&course.TotalLessons,
		&course.Level.ID,
		&course.Level.Code,
		&course.Level.Name,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, utils.ErrCourseNotFound
		}
		return nil, err
	}

	modules, err := r.listModules(ctx, courseID, userID)
	if err != nil {
		return nil, err
	}
	course.Modules = modules
	if _, err := r.q.Exec(ctx, "SELECT record_course_completion($1,$2)", userID, courseID); err != nil {
		return nil, err
	}
	if err := r.q.QueryRow(ctx, `SELECT (SELECT completed_at FROM course_completions WHERE user_id=$1 AND course_id=$2)`, userID, courseID).
		Scan(&course.Progress.CompletedAt); err != nil {
		return nil, err
	}
	p := &course.Progress
	p.IsCompleted = p.CompletedAt != nil
	for _, m := range modules {
		if m.IsMandatory {
			p.MandatoryModules++
			if m.Status == model.StatusCompleted {
				p.CompletedMandatoryModules++
			}
		} else {
			p.OptionalModules++
			if m.Status == model.StatusCompleted {
				p.CompletedOptionalModules++
			}
		}
	}
	if p.IsCompleted {
		p.CompletionPercentage = 100
	} else if p.MandatoryModules > 0 {
		p.CompletionPercentage = 100 * p.CompletedMandatoryModules / p.MandatoryModules
	}

	return &course, nil
}

func (r *dbRepository) GetLessonDetail(ctx context.Context, lessonID uuid.UUID) (*model.LessonDetail, error) {
	const query = `
		SELECT
			ls.id,
			ls.slug,
			ls.title,
			COALESCE(ls.content, '{}'::jsonb)::text
		FROM lessons ls
		JOIN modules m ON m.id = ls.module_id
		JOIN courses c ON c.id = m.course_id
		JOIN levels l ON l.id = c.level_id
		WHERE ls.id = $1
			AND l.is_active = true
			AND c.is_published = true
			AND m.is_published = true
			AND ls.is_published = true
	`

	var lesson model.LessonDetail
	if err := r.q.QueryRow(ctx, query, lessonID).Scan(
		&lesson.ID,
		&lesson.Slug,
		&lesson.Title,
		&lesson.Content,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, utils.ErrLessonNotFound
		}
		return nil, err
	}
	clean, err := contenthtml.JSON([]byte(lesson.Content))
	if err != nil {
		return nil, err
	}
	lesson.Content = string(clean)

	return &lesson, nil
}

func (r *dbRepository) ListLessons(ctx context.Context, courseID, userID uuid.UUID) ([]model.ModuleLesson, error) {
	const courseQuery = `
		SELECT c.id
		FROM courses c
		JOIN levels l ON l.id = c.level_id
		WHERE c.id = $1 AND c.is_published = true AND l.is_active = true
	`

	if err := r.q.QueryRow(ctx, courseQuery, courseID).Scan(&courseID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, utils.ErrCourseNotFound
		}
		return nil, err
	}

	modules, err := r.listModules(ctx, courseID, userID)
	if err != nil {
		return nil, err
	}

	items := make([]model.ModuleLesson, 0, len(modules))
	moduleIndexes := make(map[uuid.UUID]int, len(modules))
	for _, module := range modules {
		items = append(items, model.ModuleLesson{
			Module:  module,
			Lessons: make([]model.Lesson, 0),
		})
		moduleIndexes[module.ID] = len(items) - 1
	}
	if len(items) == 0 {
		return items, nil
	}

	const lessonQuery = `
		SELECT
			ls.id,
			ls.module_id,
			ls.slug,
			ls.title,
			CASE
				WHEN EXISTS (
					SELECT 1
					FROM module_prerequisites mp
					LEFT JOIN user_module_progress prerequisite_progress
						ON prerequisite_progress.module_id = mp.required_module_id
						AND prerequisite_progress.user_id = $2
					WHERE mp.module_id = ls.module_id
						AND COALESCE(prerequisite_progress.status::text, '') <> 'completed'
				) OR EXISTS (
					SELECT 1
					FROM lesson_prerequisites lp
					LEFT JOIN user_lesson_progress prerequisite_progress
						ON prerequisite_progress.lesson_id = lp.required_lesson_id
						AND prerequisite_progress.user_id = $2
					WHERE lp.lesson_id = ls.id
						AND COALESCE(prerequisite_progress.status::text, '') <> 'completed'
				) THEN 'locked'
				ELSE COALESCE(lesson_progress.status::text, 'unlocked')
			END
		FROM lessons ls
		JOIN modules m ON m.id = ls.module_id
		LEFT JOIN user_lesson_progress lesson_progress
			ON lesson_progress.lesson_id = ls.id
			AND lesson_progress.user_id = $2
		WHERE m.course_id = $1
			AND m.is_published = true
			AND ls.is_published = true
		ORDER BY m.order_index ASC, ls.order_index ASC
	`

	lessonRows, err := r.q.Query(ctx, lessonQuery, courseID, userID)
	if err != nil {
		return nil, err
	}
	defer lessonRows.Close()

	for lessonRows.Next() {
		var lesson model.Lesson
		var moduleID uuid.UUID
		if err := lessonRows.Scan(
			&lesson.ID,
			&moduleID,
			&lesson.Slug,
			&lesson.Title,
			&lesson.Status,
		); err != nil {
			return nil, err
		}

		if index, ok := moduleIndexes[moduleID]; ok {
			items[index].Lessons = append(items[index].Lessons, lesson)
		}
	}
	if err := lessonRows.Err(); err != nil {
		return nil, err
	}

	return items, nil
}

func (r *dbRepository) listModules(ctx context.Context, courseID, userID uuid.UUID) ([]model.Module, error) {
	const query = `
		SELECT
			m.id,
			m.slug,
			m.title,
			m.description,
			m.is_mandatory,
			m.is_entry,
			CASE
				WHEN EXISTS (
					SELECT 1
					FROM module_prerequisites mp
					LEFT JOIN user_module_progress prerequisite_progress
						ON prerequisite_progress.module_id = mp.required_module_id
						AND prerequisite_progress.user_id = $2
					WHERE mp.module_id = m.id
						AND COALESCE(prerequisite_progress.status::text, '') <> 'completed'
				) THEN 'locked'
				ELSE COALESCE(module_progress.status::text, 'unlocked')
			END,
			COALESCE(m.estimated_minutes, 0)
		FROM modules m
		LEFT JOIN user_module_progress module_progress
			ON module_progress.module_id = m.id
			AND module_progress.user_id = $2
		WHERE m.course_id = $1 AND m.is_published = true
		ORDER BY m.order_index ASC
	`

	rows, err := r.q.Query(ctx, query, courseID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	modules := make([]model.Module, 0)
	for rows.Next() {
		var module model.Module
		if err := rows.Scan(
			&module.ID,
			&module.Slug,
			&module.Title,
			&module.Description,
			&module.IsMandatory,
			&module.IsEntry,
			&module.Status,
			&module.EstimatedMinutes,
		); err != nil {
			return nil, err
		}
		modules = append(modules, module)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return modules, nil
}

func (r *dbRepository) List(ctx context.Context) ([]model.Course, error) {
	const query = `
		SELECT
			c.id,
			c.slug,
			c.title,
			c.description,
			c.thumbnail_url,
			COALESCE((
				SELECT SUM(m.estimated_minutes)::integer
				FROM modules m
				WHERE m.course_id = c.id
					AND m.is_published = true
			), 0),
			(
				SELECT COUNT(*)::integer
				FROM modules m
				JOIN lessons ls ON ls.module_id = m.id
				WHERE m.course_id = c.id
					AND m.is_published = true
					AND ls.is_published = true
			),
			l.id,
			l.code,
			l.name
		FROM courses c
		JOIN levels l ON l.id = c.level_id
		WHERE c.is_published = true AND l.is_active = true
		ORDER BY l.order_index ASC, c.order_index ASC, c.created_at ASC
	`

	rows, err := r.q.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	courses := make([]model.Course, 0)
	for rows.Next() {
		var item model.Course
		if err := rows.Scan(
			&item.ID,
			&item.Slug,
			&item.Title,
			&item.Description,
			&item.ThumbnailUrl,
			&item.TotalMinutes,
			&item.TotalLessons,
			&item.Level.ID,
			&item.Level.Code,
			&item.Level.Name,
		); err != nil {
			return nil, err
		}
		courses = append(courses, item)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return courses, nil
}
