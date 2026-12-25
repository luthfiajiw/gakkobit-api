package achievement

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
)

var (
	ErrInvalidTargets  = errors.New("isi empat target bertingkat dan alasan perubahan")
	ErrTargetNotFound  = errors.New("pencapaian bertingkat tidak ditemukan")
	ErrTargetOrder     = errors.New("target harus positif dan meningkat pada setiap tingkat")
)

func (r Repository) definitions(ctx context.Context) ([]definition, error) {
	rows, err := r.querier(ctx).Query(ctx, "SELECT code,targets FROM achievement_target_overrides")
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

func (s *Service) AdminCatalog(ctx context.Context) ([]Achievement, error) {
	definitions, err := s.repo.definitions(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]Achievement, 0, len(definitions))
	for _, d := range definitions {
		items = append(items, Achievement{
			Code:        d.code,
			Name:        d.name,
			Category:    d.category,
			Icon:        d.icon,
			Description: d.description,
			Targets:     d.targets,
			Awards:      []Award{},
		})
	}
	return items, nil
}

func (s *Service) UpdateTargets(ctx context.Context, admin uuid.UUID, code string, targets []int64, reason string) error {
	trimmedReason := strings.TrimSpace(reason)
	if trimmedReason == "" || len(reason) > 1000 || len(targets) != 4 {
		return ErrInvalidTargets
	}
	index := slices.IndexFunc(catalog, func(d definition) bool { return d.code == code && len(d.targets) == 4 })
	if index < 0 {
		return ErrTargetNotFound
	}
	for i, target := range targets {
		if target <= 0 || target > 100_000_000 || (i > 0 && target <= targets[i-1]) {
			return ErrTargetOrder
		}
	}
	return s.repo.updateTargets(ctx, admin, code, targets, trimmedReason)
}

func (r Repository) updateTargets(ctx context.Context, admin uuid.UUID, code string, targets []int64, reason string) error {
	_, err := r.querier(ctx).Exec(ctx, `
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
