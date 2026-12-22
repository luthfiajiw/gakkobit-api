package course

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/internal/course/model"
)

func recommend(units []model.PathUnit) *uuid.UUID {
	var resume, available *model.PathNode
	for _, unit := range units {
		for i := range unit.Activities {
			node := &unit.Activities[i]
			if node.Skipped {
				continue
			}
			switch node.Status {
			case "in_progress":
				if resume == nil || node.Updated.After(resume.Updated) {
					resume = node
				}
			case "available":
				if available == nil || node.UnlockedAt.After(available.UnlockedAt) {
					available = node
				}
			}
		}
	}
	if resume != nil {
		return &resume.ID
	}
	if available != nil {
		return &available.ID
	}
	return nil
}

func (r activityRepository) path(ctx context.Context, svc Service, user, requested uuid.UUID) (model.LearningPath, error) {
	result := model.LearningPath{Courses: []model.Course{}, Units: []model.PathUnit{}}
	courses, err := svc.GetList(ctx)
	if err != nil {
		return result, err
	}
	result.Courses = append(result.Courses, courses.Data...)
	if requested == uuid.Nil && len(result.Courses) > 0 {
		err = r.q.QueryRow(ctx, `WITH recent AS (
			SELECT m.course_id,p.updated_at FROM user_lesson_progress p
			JOIN lessons s ON s.id=p.lesson_id AND s.is_published JOIN modules m ON m.id=s.module_id AND m.is_published
			WHERE p.user_id=$1 AND p.status IN ('in_progress','completed')
			UNION ALL
			SELECT m.course_id,p.updated_at FROM user_module_progress p JOIN modules m ON m.id=p.module_id AND m.is_published
			WHERE p.user_id=$1 AND p.status IN ('in_progress','completed')
			UNION ALL
			SELECT a.course_id,p.updated_at FROM user_lesson_activity_progress p
			JOIN published_learning_activities a ON a.id=p.activity_id WHERE p.user_id=$1 AND NOT p.skipped
			UNION ALL
			SELECT x.course_id,p.completed_at FROM user_lesson_activity_item_progress p
			JOIN published_learning_items x ON x.activity_item_id=p.activity_item_id WHERE p.user_id=$1
		), latest AS (SELECT course_id,max(updated_at) AS at FROM recent GROUP BY course_id)
		SELECT c.id FROM courses c JOIN levels l ON l.id=c.level_id LEFT JOIN latest ON latest.course_id=c.id
		WHERE c.is_published AND l.is_active
		ORDER BY latest.at DESC NULLS LAST,l.order_index,c.order_index,c.created_at,c.id LIMIT 1`, user).Scan(&requested)
		if err != nil {
			return result, err
		}
	}
	if requested == uuid.Nil {
		return result, nil
	}
	for _, course := range result.Courses {
		if course.ID == requested {
			result.CourseID = requested
			break
		}
	}
	if result.CourseID == uuid.Nil {
		return result, pgx.ErrNoRows
	}
	rows, err := r.q.Query(ctx, `SELECT m.id,m.title,m.order_index,a.id,a.activity_type,a.title,a.estimated_minutes,
		a.lesson_id,a.prerequisite_title,completed_learning_prerequisite($1,a.lesson_id,a.module_id),
		count(*),count(ip.completed_at),coalesce(ap.skipped,false),greatest(ap.updated_at,max(ip.completed_at))
		FROM published_learning_activities a JOIN modules m ON m.id=a.module_id
		JOIN published_learning_items x ON x.activity_id=a.id
		LEFT JOIN user_lesson_activity_progress ap ON ap.activity_id=a.id AND ap.user_id=$1
		LEFT JOIN user_lesson_activity_item_progress ip ON ip.activity_item_id=x.activity_item_id AND ip.user_id=$1
		WHERE a.course_id=$2
		GROUP BY m.id,a.id,a.activity_type,a.title,a.estimated_minutes,a.lesson_id,a.module_id,a.prerequisite_title,
			a.lesson_order,a.order_index,ap.skipped,ap.updated_at
		ORDER BY m.order_index,m.id,a.lesson_order NULLS LAST,a.lesson_id,a.order_index,a.id`, user, requested)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var unit model.PathUnit
		var node model.PathNode
		var lesson *uuid.UUID
		var unlocked, updated *time.Time
		if err := rows.Scan(&unit.ModuleID, &unit.Title, &unit.Order, &node.ID, &node.Type, &node.Title, &node.Minutes,
			&lesson, &node.Prerequisite.Title, &unlocked, &node.Total, &node.Completed, &node.Skipped, &updated); err != nil {
			return result, err
		}
		node.Prerequisite.Type, node.Prerequisite.ID = "module_completed", unit.ModuleID
		if lesson != nil {
			node.Prerequisite.Type, node.Prerequisite.ID = "lesson_completed", *lesson
		}
		node.Status = "locked"
		switch {
		case unlocked == nil:
			node.Completed, node.Skipped = 0, false
		case node.Completed == node.Total:
			node.Status, node.Skipped = "completed", false
		case updated != nil && !node.Skipped || node.Completed > 0:
			node.Status = "in_progress"
		default:
			node.Status = "available"
		}
		if unlocked != nil {
			node.Prerequisite.IsCompleted, node.UnlockedAt = true, *unlocked
		}
		if updated != nil {
			node.Updated = *updated
		}
		last := len(result.Units) - 1
		if last < 0 || result.Units[last].ModuleID != unit.ModuleID {
			result.Units = append(result.Units, unit)
			last++
		}
		section := &result.Units[last]
		section.Activities = append(section.Activities, node)
		section.Summary.Add(node)
		result.Summary.Add(node)
	}
	result.RecommendedActivityID = recommend(result.Units)
	return result, rows.Err()
}
