package certificate

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/pkg/utils"
)

type correction struct {
	ID            uuid.UUID `json:"id"`
	CertificateID uuid.UUID `json:"certificate_id"`
	RequestedName string    `json:"requested_name"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}

func (s *Service) requestCorrection(c fiber.Ctx, id uuid.UUID) error {
	var input struct {
		Recipient string `json:"recipient_name"`
	}
	if c.Bind().Body(&input) != nil {
		return reply(c, 400, nil, errInvalid)
	}
	name, err := recipientName(input.Recipient)
	if err != nil {
		return reply(c, 400, nil, err)
	}
	request, err := s.repo.requestCorrection(c.Context(), owner(c), id, name)
	return reply(c, 201, request, err)
}

func (r Repository) requestCorrection(ctx context.Context, user, id uuid.UUID, name string) (uuid.UUID, error) {
	var request uuid.UUID
	err := r.q.QueryRow(ctx, `
        INSERT INTO certificate_corrections(certificate_id,requested_name)
        SELECT id,$3 FROM course_certificates WHERE id=$1 AND user_id=$2 AND status='issued'
        ON CONFLICT (certificate_id) WHERE status='pending'
        DO UPDATE SET requested_name=excluded.requested_name
        RETURNING id
    `, id, user, name).Scan(&request)
	return request, err
}

func (s *Service) adminList(c fiber.Ctx) error {
	items, total, err := s.repo.adminList(c.Context(), utils.ParsePaginationParams(c))
	return reply(c, 200, fiber.Map{"items": items, "total": total}, err)
}

func (r Repository) adminList(ctx context.Context, p utils.PaginationParams) ([]Document, int, error) {
	const filter = " WHERE (certificate_code ILIKE '%'||$1||'%' OR course_title ILIKE '%'||$1||'%')"
	var total int
	if err := r.q.QueryRow(ctx, "SELECT count(*) FROM course_certificates"+filter, p.Search).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.q.Query(ctx, "SELECT "+documentColumns+" FROM course_certificates"+filter+" ORDER BY created_at DESC LIMIT $2 OFFSET $3", p.Search, p.Limit, p.Offset())
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Document{}
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, d)
	}
	return items, total, rows.Err()
}

func (s *Service) corrections(c fiber.Ctx) error {
	items, err := s.repo.corrections(c.Context(), utils.ParsePaginationParams(c))
	return reply(c, 200, items, err)
}

func (r Repository) corrections(ctx context.Context, p utils.PaginationParams) ([]correction, error) {
	rows, err := r.q.Query(ctx, `
        SELECT id,certificate_id,requested_name,status,created_at FROM certificate_corrections
        WHERE status='pending' AND requested_name ILIKE '%'||$1||'%'
        ORDER BY created_at DESC LIMIT $2 OFFSET $3
    `, p.Search, p.Limit, p.Offset())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []correction{}
	for rows.Next() {
		var item correction
		if err := rows.Scan(&item.ID, &item.CertificateID, &item.RequestedName, &item.Status, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) revoke(c fiber.Ctx, id uuid.UUID) error {
	var input struct {
		Reason string `json:"reason"`
	}
	if c.Bind().Body(&input) != nil || !validReason(input.Reason) {
		return reply(c, 400, nil, errInvalid)
	}
	err := s.tx.Exec(c.Context(), func(tx pgx.Tx) error {
		r := s.repo.UseTx(tx)
		return r.revoke(c.Context(), owner(c), id, input.Reason)
	})
	return reply(c, 200, nil, err)
}

func validReason(reason string) bool { return strings.TrimSpace(reason) != "" && len(reason) <= 1000 }

func (r Repository) revoke(ctx context.Context, admin, id uuid.UUID, reason string) error {
	var ignored int
	return r.q.QueryRow(ctx, `
        WITH updated AS (
            UPDATE course_certificates SET status='revoked' WHERE id=$1 AND status='issued' RETURNING id
        )
        INSERT INTO certificate_audit(certificate_id,actor_id,action,reason)
        SELECT id,$2,'revoke',$3 FROM updated RETURNING 1
    `, id, admin, strings.TrimSpace(reason)).Scan(&ignored)
}

func (s *Service) reissue(c fiber.Ctx, id uuid.UUID) error {
	if !s.enabled {
		return reply(c, 503, nil, errDisabled)
	}
	var input struct {
		Reason string `json:"reason"`
	}
	if c.Bind().Body(&input) != nil || !validReason(input.Reason) {
		return reply(c, 400, nil, errInvalid)
	}
	var result Document
	err := s.tx.Exec(c.Context(), func(tx pgx.Tx) error {
		r := s.repo.UseTx(tx)
		var request, user uuid.UUID
		var name string
		if err := r.q.QueryRow(c.Context(), `
            SELECT req.id,req.requested_name,cert.user_id FROM certificate_corrections req
            JOIN course_certificates cert ON cert.id=req.certificate_id
            WHERE cert.id=$1 AND cert.status='issued' AND req.status='pending'
            FOR UPDATE OF req
        `, id).Scan(&request, &name, &user); err != nil {
			return err
		}
		original, err := r.owned(c.Context(), user, id)
		if err != nil {
			return err
		}
		if original.Status != "issued" {
			return errConflict
		}
		original.Recipient = name
		result, err = insertWithCode(c.Context(), r, user, original, &id)
		if err != nil {
			return err
		}
		if _, err = r.q.Exec(c.Context(), "UPDATE certificate_corrections SET status='approved' WHERE id=$1", request); err != nil {
			return err
		}
		_, err = r.q.Exec(c.Context(), `
            INSERT INTO certificate_audit(certificate_id,actor_id,action,reason) VALUES($1,$2,'reissue',$3)
        `, id, owner(c), strings.TrimSpace(input.Reason))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = errConflict
	}
	return reply(c, 202, result, err)
}
