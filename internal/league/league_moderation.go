package league

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"nihon-no-hikari-api/pkg/utils"
)

func (s *Service) moderate(c fiber.Ctx) error {
	user, err := uuid.Parse(c.Params("user"))
	var input struct {
		Reason     string `json:"reason"`
		XPDelta    *int64 `json:"xp_delta"`
		Disqualify bool   `json:"disqualify"`
	}
	if err != nil || c.Bind().Body(&input) != nil || strings.TrimSpace(input.Reason) == "" || len(input.Reason) > 1000 ||
		input.Disqualify == (input.XPDelta != nil) || (input.XPDelta != nil && (*input.XPDelta > 1000000 || *input.XPDelta < -1000000 || *input.XPDelta == 0)) {
		return c.Status(400).JSON(utils.ErrorRes{Error: "Pilih satu tindakan dan isi alasan moderasi."})
	}
	admin, ok := utils.GetUserID(c)
	if !ok {
		return c.Status(401).JSON(utils.ErrorRes{Error: "Pengguna tidak terautentikasi."})
	}
	err = s.withLock(c.Context(), func(txCtx context.Context) error {
		return s.repo.moderateMember(txCtx, admin, user, input.XPDelta, input.Disqualify, input.Reason)
	})
	return respond(c, nil, err)
}

func (r Repository) moderateMember(ctx context.Context, admin, user uuid.UUID, delta *int64, disqualify bool, reason string) error {
	var ignored int
	return r.querier(ctx).QueryRow(ctx, `
        WITH change AS (
            UPDATE league_memberships SET withdrawn=$2, xp=GREATEST(0,xp+COALESCE($3,0)), score_at=clock_timestamp()
            WHERE user_id=$1 AND starts_at=league_week(now()) AND NOT withdrawn AND final_rank IS NULL
            RETURNING user_id,starts_at
        )
        INSERT INTO league_moderation_actions(admin_id,user_id,starts_at,xp_delta,reason)
        SELECT $4,user_id,starts_at,$3,$5 FROM change RETURNING 1
    `, user, disqualify, delta, admin, strings.TrimSpace(reason)).Scan(&ignored)
}
