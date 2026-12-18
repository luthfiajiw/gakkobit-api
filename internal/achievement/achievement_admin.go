package achievement

import (
	"context"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"nihon-no-hikari-api/pkg/utils"
)

func (r Repository) definitions(ctx context.Context) ([]definition, error) {
	rows, err := r.q.Query(ctx, "SELECT code,targets FROM achievement_target_overrides")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	overrides := make(map[string][]int64)
	for rows.Next() {
		var code string
		var targets []int64
		if err := rows.Scan(&code, &targets); err != nil {
			return nil, err
		}
		overrides[code] = targets
	}
	definitions := slices.Clone(catalog)
	for i, d := range definitions {
		if targets, ok := overrides[d.code]; ok {
			definitions[i].targets = targets
		}
	}
	return definitions, rows.Err()
}

func (s *Service) adminCatalog(c fiber.Ctx) error {
	definitions, err := s.repo.definitions(c.Context())
	if err != nil {
		return response(c, nil, err)
	}
	items := []Achievement{}
	for _, d := range definitions {
		items = append(items, Achievement{Code: d.code, Name: d.name, Category: d.category, Icon: d.icon, Description: d.description, Targets: d.targets, Awards: []Award{}})
	}
	return response(c, items, nil)
}

func (s *Service) adminTargets(c fiber.Ctx) error {
	var input struct {
		Targets []int64 `json:"targets"`
		Reason  string  `json:"reason"`
	}
	if c.Bind().Body(&input) != nil || strings.TrimSpace(input.Reason) == "" || len(input.Reason) > 1000 || len(input.Targets) != 4 {
		return c.Status(400).JSON(utils.ErrorRes{Error: "Isi empat target bertingkat dan alasan perubahan."})
	}
	code := c.Params("code")
	index := slices.IndexFunc(catalog, func(d definition) bool { return d.code == code && len(d.targets) == 4 })
	if index < 0 {
		return c.Status(404).JSON(utils.ErrorRes{Error: "Pencapaian bertingkat tidak ditemukan."})
	}
	for i, target := range input.Targets {
		if target <= 0 || target > 100_000_000 || (i > 0 && target <= input.Targets[i-1]) {
			return c.Status(400).JSON(utils.ErrorRes{Error: "Target harus positif dan meningkat pada setiap tingkat."})
		}
	}
	return response(c, nil, s.repo.updateTargets(c.Context(), userID(c), code, input.Targets, strings.TrimSpace(input.Reason)))
}

func (r Repository) updateTargets(ctx context.Context, admin uuid.UUID, code string, targets []int64, reason string) error {
	_, err := r.q.Exec(ctx, `
        WITH changed AS (
            INSERT INTO achievement_target_overrides(code,targets,reason,admin_id) VALUES($1,$2,$3,$4)
            ON CONFLICT(code) DO UPDATE SET targets=excluded.targets,reason=excluded.reason,admin_id=excluded.admin_id,updated_at=now()
            RETURNING code
        ), audited AS (
            INSERT INTO achievement_target_audit(code,targets,reason,admin_id) SELECT code,$2,$3,$4 FROM changed
        )
        INSERT INTO achievement_refresh_queue(user_id,historical)
        SELECT id,true FROM users ON CONFLICT(user_id) DO UPDATE SET queued_at=clock_timestamp()
    `, code, targets, reason, admin)
	return err
}
