package learningaccess

import (
	"context"
	"os"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/middleware"
	"nihon-no-hikari-api/pkg/utils"
)

type contextKey struct{}
type Policy struct {
	ids        map[string]map[uuid.UUID]bool
	phrases    map[string]bool
	topicSizes map[uuid.UUID]int
}

func From(ctx context.Context) *Policy {
	p, _ := ctx.Value(contextKey{}).(*Policy)
	return p
}
func (p *Policy) Allows(kind string, id uuid.UUID) bool { return p == nil || p.ids[kind][id] }
func (p *Policy) Phrase(source, key string) bool        { return p == nil || p.phrases[source+":"+key] }
func (p *Policy) Count(id uuid.UUID) int                { return p.topicSizes[id] }
func (p *Policy) IDs(kind string) []string {
	if p == nil {
		return nil
	}
	out := make([]string, 0, len(p.ids[kind]))
	for id := range p.ids[kind] {
		out = append(out, id.String())
	}
	return out
}
func Filter[T any](ctx context.Context, items []T, kind string, id func(T) uuid.UUID) []T {
	p := From(ctx)
	if p == nil {
		return items
	}
	return slices.DeleteFunc(items, func(item T) bool { return !p.Allows(kind, id(item)) })
}
func Locked(c fiber.Ctx) error {
	return c.Status(403).JSON(fiber.Map{"success": false, "error": "Selesaikan materi prasyarat di Jalur Belajar untuk membuka latihan ini."})
}
func Load(ctx context.Context, q db.Querier, user uuid.UUID) (*Policy, error) {
	rows, err := q.Query(ctx, `SELECT g.activity_type,g.source_type,g.source_id,g.item_key,coalesce(v.topic_id,p.topic_id)
		FROM learning_grants($1) g LEFT JOIN kotoba_vocabularies v ON g.activity_type='kotoba' AND v.id=g.source_id
		LEFT JOIN grammar_points p ON g.activity_type='grammar' AND p.id=g.source_id`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	p := &Policy{map[string]map[uuid.UUID]bool{}, map[string]bool{}, map[uuid.UUID]int{}}
	for rows.Next() {
		var kind, source, key string
		var id uuid.UUID
		var topic *uuid.UUID
		if err := rows.Scan(&kind, &source, &id, &key, &topic); err != nil {
			return nil, err
		}
		if kind == "speaking" {
			p.phrases[source+":"+key] = true
			continue
		}
		if p.ids[source] == nil {
			p.ids[source] = map[uuid.UUID]bool{}
		}
		p.ids[source][id] = true
		if topic != nil {
			p.topicSizes[*topic]++
		}
	}
	return p, rows.Err()
}

func Register(app *fiber.App, auth middleware.Middleware, q db.Querier) {
	if os.Getenv("LEARNING_ACCESS_ENFORCED") != "true" {
		return
	}
	for _, prefix := range []string{"kotoba", "kanji", "grammar", "readings", "listening", "speaking", "practice", "srs"} {
		app.Use("/api/v1/"+prefix, auth.AuthMiddleware(), func(c fiber.Ctx) error {
			c.Set("Cache-Control", "private, no-store")
			user, ok := c.Locals(utils.UserIDKey).(uuid.UUID)
			if !ok {
				return c.SendStatus(401)
			}
			p, err := Load(c.Context(), q, user)
			if err != nil {
				return c.Status(503).JSON(fiber.Map{"success": false, "error": "Akses latihan belum dapat diperiksa."})
			}
			if prefix == "listening" {
				parts := strings.Split(strings.Trim(c.Path(), "/"), "/")
				if len(parts) >= 5 && strings.EqualFold(parts[3], "attempts") {
					var set uuid.UUID
					if err := q.QueryRow(c.Context(), `SELECT set_id FROM listening_attempts WHERE user_id=$1 AND id=$2`, user, parts[4]).Scan(&set); err != nil || !p.Allows("listening", set) {
						return Locked(c)
					}
				}
			}
			c.SetContext(context.WithValue(c.Context(), contextKey{}, p))
			return c.Next()
		})
	}
}
