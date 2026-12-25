package srs

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/internal/kanji"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

func RegisterActivityEnrollment(app *fiber.App, tx db.WithTx, auth middleware.Middleware) {
	if os.Getenv("LEARNING_PATH_ENABLED") == "false" {
		return
	}
	app.Post("/api/v1/learning-activities/:id/srs", auth.AuthMiddleware(), func(c fiber.Ctx) error {
		id, err := uuid.Parse(c.Params("id"))
		if err != nil {
			return c.Status(400).JSON(utils.ErrorRes{Error: "ID latihan tidak valid."})
		}
		user, ok := utils.GetUserID(c)
		if !ok {
			return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
		}
		count, err := enrollActivity(c.Context(), tx, user, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return c.Status(403).JSON(utils.ErrorRes{Error: "Latihan belum tersedia untuk SRS."})
		}
		if err != nil {
			return c.Status(500).JSON(utils.ErrorRes{Error: "Kartu gagal ditambahkan."})
		}
		return c.JSON(fiber.Map{"success": true, "data": fiber.Map{"added": count}})
	})
}

func enrollActivity(ctx context.Context, tx db.WithTx, user, id uuid.UUID) (int64, error) {
	var added int64
	err := tx.Exec(ctx, func(q pgx.Tx) error {
		rows, err := q.Query(ctx, `SELECT x.source_type,x.level_id,x.package_id,array_agg(x.source_id::text ORDER BY x.order_index)
			FROM published_learning_items x
			WHERE x.activity_id=$1 AND completed_learning_prerequisite($2,x.lesson_id,x.module_id) IS NOT NULL
			    AND x.activity_type IN ('kotoba','grammar','kanji')
			GROUP BY x.source_type,x.level_id,x.package_id`, id, user)
		if err != nil {
			return err
		}
		defer rows.Close()
		batch := &pgx.Batch{}
		for rows.Next() {
			var kind, pack string
			var level uuid.UUID
			var ids []string
			if err := rows.Scan(&kind, &level, &pack, &ids); err != nil {
				return err
			}
			source := map[string]string{"kanji": "kanji_set", "grammar": "grammar_topic", "vocabulary": "kotoba_topic"}[kind]
			if kind == "kanji" {
				_, n, _ := strings.Cut(pack, ":")
				number, err := strconv.Atoi(n)
				if err != nil {
					return err
				}
				pack = kanji.DeterministicSetID(level, number).String()
			}
			batch.Queue(`INSERT INTO srs_enrollments(user_id,source_type,source_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, user, source, pack)
			batch.Queue(`INSERT INTO srs_cards(user_id,item_type,item_id,source_type,source_id)
				SELECT $1,$2,unnest($3::uuid[]),$4,$5 ON CONFLICT DO NOTHING`, user, kind, ids, source, pack)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if batch.Len() == 0 {
			return pgx.ErrNoRows
		}
		results := q.SendBatch(ctx, batch)
		defer results.Close()
		for i := 0; i < batch.Len(); i++ {
			tag, err := results.Exec()
			if err != nil {
				return err
			}
			if i%2 == 1 {
				added += tag.RowsAffected()
			}
		}
		return results.Close()
	})
	return added, err
}
