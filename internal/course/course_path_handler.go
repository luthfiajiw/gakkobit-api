package course

import (
	"context"
	"encoding/json"
	"os"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

const openItems = ` FROM published_learning_items x WHERE x.activity_id=$2
	AND completed_learning_prerequisite($1,x.lesson_id,x.module_id) IS NOT NULL `

func (r activityRepository) detail(ctx context.Context, user, id uuid.UUID) (json.RawMessage, error) {
	var data []byte
	err := r.q.QueryRow(ctx, `SELECT jsonb_build_object('id',a.id,'title',a.title,'description',a.description,
		'activity_type',a.activity_type,'level',l.code,'course_id',x.course_id,'lesson_id',a.lesson_id,'module_id',x.module_id,
		'items',jsonb_agg(jsonb_build_object('id',x.activity_item_id,'source_id',x.source_id,'source_type',x.source_type,
		'item_key',x.item_key,'label',x.label,'detail',x.detail,'completed',ip.completed_at IS NOT NULL,
		'in_srs',sc.item_id IS NOT NULL) ORDER BY x.order_index))
		FROM published_learning_items x JOIN lesson_activities a ON a.id=x.activity_id
		JOIN levels l ON l.id=x.level_id
		LEFT JOIN user_lesson_activity_item_progress ip ON ip.user_id=$1 AND ip.activity_item_id=x.activity_item_id
		LEFT JOIN srs_cards sc ON sc.user_id=$1 AND sc.item_type::text=x.source_type AND sc.item_id=x.source_id AND x.item_key=''
		WHERE x.activity_id=$2 AND completed_learning_prerequisite($1,x.lesson_id,x.module_id) IS NOT NULL
		GROUP BY a.id,x.course_id,x.module_id,l.code`, user, id).Scan(&data)
	return data, err
}

func RegisterPath(app *fiber.App, svc Service, q db.Querier, tx db.WithTx, auth middleware.Middleware) {
	if os.Getenv("LEARNING_PATH_ENABLED") == "false" {
		return
	}
	r := activityRepository{q, tx}
	path := func(c fiber.Ctx) error {
		var course uuid.UUID
		if input := c.Params("course"); input != "" {
			id, err := uuid.Parse(input)
			if err != nil {
				return pathError(c, 400, "ID kursus tidak valid.")
			}
			course = id
		}
		user, ok := utils.GetUserID(c)
		if !ok {
			return pathError(c, 401, "Pengguna tidak terautentikasi.")
		}
		data, err := r.path(c.Context(), svc, user, course)
		return pathReply(c, data, err)
	}
	app.Get("/api/v1/learning-path", auth.AuthMiddleware(), path)
	app.Get("/api/v1/learning-path/library", auth.AuthMiddleware(), func(c fiber.Ctx) error {
		user, ok := utils.GetUserID(c)
		if !ok {
			return pathError(c, 401, "Pengguna tidak terautentikasi.")
		}
		var data []byte
		err := q.QueryRow(c.Context(), `WITH studied AS (
			SELECT source_type,source_id,item_key FROM learning_item_history WHERE user_id=$1
			UNION
			SELECT i.source_type,i.source_id,i.item_key FROM lesson_activity_items i
			JOIN user_lesson_activity_item_progress p ON p.activity_item_id=i.id WHERE p.user_id=$1
		) SELECT coalesce(jsonb_object_agg(activity_type,jsonb_build_object('available',available,'studied',studied)),'{}') FROM (
			SELECT activity_type,count(*) AS available,count(s.source_id) AS studied FROM learning_grants($1) g
			LEFT JOIN studied s USING(source_type,source_id,item_key) GROUP BY activity_type
		) counts`, user).Scan(&data)
		return pathReply(c, fiber.Map{
			"enforced": os.Getenv("LEARNING_ACCESS_ENFORCED") == "true",
			"counts":   json.RawMessage(data),
		}, err)
	})
	app.Get("/api/v1/courses/:course/learning-path", auth.AuthMiddleware(), path)
	handle := func(c fiber.Ctx) error {
		user, ok := utils.GetUserID(c)
		if !ok {
			return pathError(c, 401, "Pengguna tidak terautentikasi.")
		}
		id, err := uuid.Parse(c.Params("id"))
		if err != nil {
			return pathError(c, 400, "ID latihan tidak valid.")
		}
		switch c.Params("action") {
		case "start", "skip":
			if c.Params("item") != "" {
				return pathReply(c, nil, pgx.ErrNoRows)
			}
			_, err = q.Exec(c.Context(), `INSERT INTO user_lesson_activity_progress(user_id,activity_id,skipped)
				SELECT $1,$2,$3 WHERE EXISTS(SELECT 1 `+openItems+`)
				ON CONFLICT(user_id,activity_id) DO UPDATE SET skipped=excluded.skipped,updated_at=now()`, user, id, c.Params("action") == "skip")
		case "study":
			item, e := uuid.Parse(c.Params("item"))
			if e != nil {
				return pathError(c, 400, "ID kosakata tidak valid.")
			}
			var valid bool
			err = q.QueryRow(c.Context(), `WITH permitted AS (
				SELECT x.source_type,x.source_id,x.item_key `+openItems+` AND x.activity_type='kotoba' AND x.activity_item_id=$3
			), studied AS (
				INSERT INTO user_lesson_activity_item_progress(user_id,activity_item_id)
				SELECT $1,x.activity_item_id FROM published_learning_items x JOIN permitted p USING(source_type,source_id,item_key)
				WHERE completed_learning_prerequisite($1,x.lesson_id,x.module_id) IS NOT NULL ON CONFLICT DO NOTHING
			), resumed AS (
				INSERT INTO user_lesson_activity_progress(user_id,activity_id)
				SELECT $1,$2 FROM permitted ON CONFLICT(user_id,activity_id)
				DO UPDATE SET skipped=false,updated_at=now()
			) SELECT EXISTS(SELECT FROM permitted)`, user, id, item).Scan(&valid)
			if err == nil && !valid {
				err = pgx.ErrNoRows
			}
		case "":
		default:
			return pathReply(c, nil, pgx.ErrNoRows)
		}
		if err != nil {
			return pathReply(c, nil, err)
		}
		data, err := r.detail(c.Context(), user, id)
		return pathReply(c, data, err)
	}
	app.Get("/api/v1/learning-activities/:id", auth.AuthMiddleware(), handle)
	app.Post("/api/v1/learning-activities/:id/:action/:item?", auth.AuthMiddleware(), handle)
}
