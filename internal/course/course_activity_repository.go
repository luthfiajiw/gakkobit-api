package course

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/internal/course/model"
	"nihon-no-hikari-api/pkg/db"
)

type activityRepository struct {
	q  db.Querier
	tx db.WithTx
}

var invalidMapping = errors.New("pemetaan latihan tidak valid")

type activityParent struct {
	id     uuid.UUID
	module bool
}

func (p activityParent) column() string {
	if p.module {
		return "module_id"
	}
	return "lesson_id"
}

func (p activityParent) levelQuery() string {
	if p.module {
		return `SELECT c.level_id FROM modules l JOIN courses c ON c.id=l.course_id WHERE l.id=$1`
	}
	return `SELECT c.level_id FROM lessons l JOIN modules m ON m.id=l.module_id JOIN courses c ON c.id=m.course_id WHERE l.id=$1`
}

func (r activityRepository) mapping(ctx context.Context, parent activityParent) ([]byte, error) {
	var data []byte
	err := r.q.QueryRow(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(a)||jsonb_build_object('items',(
		SELECT coalesce(jsonb_agg(to_jsonb(i)||jsonb_build_object('label',x.label,'package_id',x.package_id,'package_title',x.package_title) ORDER BY i.order_index),'[]')
		FROM lesson_activity_items i LEFT JOIN learning_content x ON x.activity_type=a.activity_type
		AND (x.source_type,x.source_id,x.item_key)=(i.source_type,i.source_id,i.item_key)
		AND x.level_id=p.level_id WHERE i.activity_id=a.id AND i.order_index IS NOT NULL)) ORDER BY a.order_index) FILTER(WHERE a.id IS NOT NULL),'[]')
		FROM (`+parent.levelQuery()+`) p LEFT JOIN lesson_activities a ON a.`+parent.column()+`=$1 AND a.order_index IS NOT NULL
		GROUP BY p.level_id`, parent.id).Scan(&data)
	return data, err
}

func (r activityRepository) search(ctx context.Context, parent activityParent, kind, query, pack string, page int, onlyUnmapped bool) ([]byte, error) {
	var data []byte
	err := r.q.QueryRow(ctx, `WITH parent AS (`+parent.levelQuery()+`), matches AS (
		SELECT x.*,EXISTS(SELECT FROM published_learning_items i
			WHERE i.activity_type=x.activity_type AND
			(i.source_type,i.source_id,i.item_key)=(x.source_type,x.source_id,x.item_key)) AS mapped
		FROM learning_content x WHERE level_id=(SELECT level_id FROM parent) AND activity_type=$2
		AND concat_ws(' ',label,detail,package_title) ILIKE '%'||$3||'%' AND ($4='' OR package_id=$4))
		SELECT (SELECT jsonb_build_object('total',count(*),'unmapped',count(*) FILTER(WHERE NOT mapped),
			'items',(SELECT coalesce(jsonb_agg(p),'[]') FROM (
			SELECT * FROM matches WHERE NOT $6 OR NOT mapped ORDER BY package_title,package_id,position,source_id,item_key
			LIMIT CASE WHEN $4='' THEN 30 ELSE NULL END OFFSET $5) p)) FROM matches WHERE NOT $6 OR NOT mapped) FROM parent`,
		parent.id, kind, query, pack, int64(page-1)*30, onlyUnmapped && pack == "").Scan(&data)
	return data, err
}

// Save the whole ordered list under one parent lock. Preserve IDs on reorder;
// the item identity, not its array index, owns the learner's progress.
func (r activityRepository) save(ctx context.Context, parent activityParent, list []model.LessonActivity) error {
	if list == nil {
		return invalidMapping
	}
	return r.tx.Exec(ctx, func(tx pgx.Tx) error {
		column := parent.column()
		var level uuid.UUID
		if err := tx.QueryRow(ctx, parent.levelQuery()+` FOR UPDATE OF l`, parent.id).Scan(&level); err != nil {
			return err
		}
		ids := []string{}
		seen := map[uuid.UUID]bool{}
		for pos, a := range list {
			if seen[a.ID] || strings.TrimSpace(a.Title) == "" || len(a.Items) == 0 ||
				a.Minutes == nil || *a.Minutes < 0 || *a.Minutes > 180 ||
				(a.Mode != "package" && a.Mode != "custom") {
				return invalidMapping
			}
			insert := a.ID == uuid.Nil
			if insert {
				a.ID = uuid.New()
			}
			seen[a.ID] = true
			ids = append(ids, a.ID.String())
			if a.Mode == "custom" {
				a.PackageID = ""
			}
			tag, err := tx.Exec(ctx, `INSERT INTO lesson_activities AS a
				(id,`+column+`,activity_type,title,description,selection_mode,order_index,estimated_minutes,is_published,package_id)
				SELECT $1::uuid,$2::uuid,$3,$4,$5,$6,$7::int,$8::int,$9::boolean,$11
				WHERE $10 OR EXISTS(SELECT FROM lesson_activities WHERE id=$1 AND `+column+`=$2)
				ON CONFLICT(id) DO UPDATE SET title=excluded.title,description=excluded.description,
				selection_mode=excluded.selection_mode,order_index=excluded.order_index,package_id=excluded.package_id,
				estimated_minutes=excluded.estimated_minutes,is_published=excluded.is_published,updated_at=now()
				WHERE a.`+column+`=$2 AND a.activity_type=$3`, a.ID, parent.id, a.Kind, a.Title, a.Description, a.Mode, pos+1, *a.Minutes, a.Published, insert, a.PackageID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return invalidMapping
			}
			var n int
			items, err := json.Marshal(a.Items)
			if err != nil {
				return err
			}
			err = tx.QueryRow(ctx, `WITH requested AS (
				SELECT v->>'source_type' AS source_type,(v->>'source_id')::uuid AS source_id,v->>'item_key' AS item_key,ord
				FROM jsonb_array_elements($1::jsonb) WITH ORDINALITY AS t(v,ord)
			), saved AS (
				INSERT INTO lesson_activity_items(activity_id,source_type,source_id,item_key,order_index)
				SELECT $2,r.source_type,r.source_id,r.item_key,r.ord FROM requested r
				JOIN learning_content x USING(source_type,source_id,item_key)
				WHERE x.level_id=$3 AND x.activity_type=$4
				ON CONFLICT(activity_id,source_type,source_id,item_key) DO UPDATE SET order_index=excluded.order_index
				RETURNING id
			), removed AS (
				UPDATE lesson_activity_items SET order_index=NULL WHERE activity_id=$2 AND order_index IS NOT NULL AND id NOT IN(SELECT id FROM saved)
			) SELECT count(*) FROM saved`, string(items), a.ID, level, a.Kind).Scan(&n)
			if err != nil {
				return err
			}
			if n != len(a.Items) {
				return invalidMapping
			}
		}
		_, err := tx.Exec(ctx, `UPDATE lesson_activities SET is_published=false,order_index=NULL,updated_at=now()
			WHERE `+column+`=$1 AND order_index IS NOT NULL AND NOT(id=ANY($2::uuid[]))`, parent.id, ids)
		return err
	})
}

func (r activityRepository) coverage(ctx context.Context, course *uuid.UUID, kind string) (json.RawMessage, error) {
	var report []byte
	err := r.q.QueryRow(ctx, `WITH mapped AS MATERIALIZED (
			SELECT * FROM published_learning_items WHERE ($1::uuid IS NULL OR course_id=$1)
			AND ($2='' OR activity_type=$2)
		), item_maps AS (
			SELECT activity_type,source_type,source_id,item_key,count(*) AS uses
			FROM mapped GROUP BY activity_type,source_type,source_id,item_key
		),
		inventory AS (
			SELECT l.code AS level,x.activity_type,count(*) AS total,count(*) FILTER (WHERE m.source_id IS NULL) AS unmapped,
				count(*) FILTER (WHERE m.uses>1) AS reused
			FROM learning_content x JOIN levels l ON l.id=x.level_id LEFT JOIN item_maps m
			USING(activity_type,source_type,source_id,item_key)
			WHERE l.is_active AND ($2='' OR x.activity_type=$2)
				AND ($1 IS NULL OR EXISTS(SELECT FROM courses c WHERE c.id=$1 AND c.level_id=x.level_id))
			GROUP BY l.code,x.activity_type ORDER BY l.code DESC,x.activity_type
		), parents AS (
			SELECT 'lesson'::text AS kind,s.id,s.title,s.module_id,s.order_index FROM lessons s
			WHERE s.is_published
			UNION ALL SELECT 'module',md.id,md.title,md.id,NULL FROM modules md WHERE md.is_published
		), targets AS (
			SELECT l.code AS level,c.title AS course,p.kind,p.id,p.title,count(m.activity_item_id) AS items,
				count(i.id) FILTER (WHERE a.is_published)-count(m.activity_item_id) AS missing,
				count(DISTINCT a.id) FILTER (WHERE NOT a.is_published) AS drafts
			FROM parents p JOIN modules md ON md.id=p.module_id JOIN courses c ON c.id=md.course_id
			JOIN levels l ON l.id=c.level_id LEFT JOIN lesson_activities a
				ON (a.lesson_id=p.id AND p.kind='lesson' OR a.module_id=p.id AND p.kind='module')
				AND a.order_index IS NOT NULL AND ($2='' OR a.activity_type=$2)
			LEFT JOIN lesson_activity_items i ON i.activity_id=a.id AND i.order_index IS NOT NULL
			LEFT JOIN mapped m ON m.activity_item_id=i.id
			WHERE md.is_published AND c.is_published AND l.is_active AND ($1 IS NULL OR c.id=$1)
			GROUP BY l.code,c.id,md.id,p.kind,p.id,p.title,p.order_index ORDER BY c.order_index,md.order_index,p.order_index NULLS LAST
		) SELECT jsonb_build_object('inventory',coalesce((SELECT jsonb_agg(inventory) FROM inventory),'[]'),
			'targets',coalesce((SELECT jsonb_agg(targets) FROM targets),'[]'),
			'courses',coalesce((SELECT jsonb_agg(jsonb_build_object('id',c.id,'title',c.title) ORDER BY c.order_index,c.id)
				FROM courses c JOIN levels l ON l.id=c.level_id WHERE c.is_published AND l.is_active),'[]'))`, course, kind).Scan(&report)
	return report, err
}
