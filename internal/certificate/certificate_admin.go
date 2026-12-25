package certificate

import (
	"context"
	"errors"
	"strings"
	"time"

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

type pendingCorrection struct {
	RequestID     uuid.UUID
	UserID        uuid.UUID
	RequestedName string
}

func validReason(reason string) bool { return strings.TrimSpace(reason) != "" && len(reason) <= 1000 }

func (s *Service) Verify(ctx context.Context, code string) (Verification, error) {
	normalized := strings.ToUpper(strings.TrimSpace(code))
	if !validCode.MatchString(normalized) {
		return Verification{}, errInvalid
	}
	return s.repo.verification(ctx, normalized)
}

func (s *Service) List(ctx context.Context, user uuid.UUID) ([]Document, error) {
	return s.repo.list(ctx, user)
}

func (s *Service) Available(ctx context.Context, user uuid.UUID) ([]AvailableCourse, error) {
	return s.repo.available(ctx, user)
}

func (s *Service) GetOwned(ctx context.Context, user, id uuid.UUID) (Document, error) {
	return s.repo.owned(ctx, user, id)
}

func (s *Service) Retry(ctx context.Context, user, id uuid.UUID) (Document, error) {
	if !s.enabled {
		return Document{}, errDisabled
	}
	return s.repo.retry(ctx, user, id)
}

func (s *Service) GetEligibility(ctx context.Context, user, courseID uuid.UUID) (Eligibility, error) {
	if err := s.repo.refreshCompletion(ctx, user, courseID); err != nil {
		return Eligibility{}, err
	}
	return s.repo.eligibility(ctx, user, courseID)
}

func (s *Service) RequestCorrection(ctx context.Context, user, id uuid.UUID, recipient string) (uuid.UUID, error) {
	name, err := recipientName(recipient)
	if err != nil {
		return uuid.Nil, err
	}
	return s.repo.requestCorrection(ctx, user, id, name)
}

func (s *Service) AdminList(ctx context.Context, p utils.PaginationParams) ([]Document, int, error) {
	return s.repo.adminList(ctx, p)
}

func (s *Service) Corrections(ctx context.Context, p utils.PaginationParams) ([]correction, error) {
	return s.repo.corrections(ctx, p)
}

func (s *Service) Revoke(ctx context.Context, admin, id uuid.UUID, reason string) error {
	if !validReason(reason) {
		return errInvalid
	}
	return s.repo.revoke(ctx, admin, id, reason)
}

func (s *Service) Reissue(ctx context.Context, admin, id uuid.UUID, reason string) (Document, error) {
	if !s.enabled {
		return Document{}, errDisabled
	}
	if !validReason(reason) {
		return Document{}, errInvalid
	}
	var result Document
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		req, err := s.repo.lockPendingCorrection(ctx, id)
		if err != nil {
			return err
		}
		original, err := s.repo.owned(ctx, req.UserID, id)
		if err != nil {
			return err
		}
		if original.Status != "issued" {
			return errConflict
		}
		original.Recipient = req.RequestedName
		result, err = insertWithCode(ctx, s.repo, req.UserID, original, &id)
		if err != nil {
			return err
		}
		if err := s.repo.approveCorrection(ctx, req.RequestID); err != nil {
			return err
		}
		return s.repo.recordAudit(ctx, id, admin, "reissue", strings.TrimSpace(reason))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = errConflict
	}
	return result, err
}

func (r Repository) requestCorrection(ctx context.Context, user, id uuid.UUID, name string) (uuid.UUID, error) {
	var request uuid.UUID
	err := r.querier(ctx).QueryRow(ctx, `
        INSERT INTO certificate_corrections(certificate_id,requested_name)
        SELECT id,$3 FROM course_certificates WHERE id=$1 AND user_id=$2 AND status='issued'
        ON CONFLICT (certificate_id) WHERE status='pending'
        DO UPDATE SET requested_name=excluded.requested_name
        RETURNING id
    `, id, user, name).Scan(&request)
	return request, err
}

func (r Repository) adminList(ctx context.Context, p utils.PaginationParams) ([]Document, int, error) {
	const filter = " WHERE (certificate_code ILIKE '%'||$1||'%' OR course_title ILIKE '%'||$1||'%')"
	var total int
	if err := r.querier(ctx).QueryRow(ctx, "SELECT count(*) FROM course_certificates"+filter, p.Search).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.querier(ctx).Query(ctx, "SELECT "+documentColumns+" FROM course_certificates"+filter+" ORDER BY created_at DESC LIMIT $2 OFFSET $3", p.Search, p.Limit, p.Offset())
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

func (r Repository) corrections(ctx context.Context, p utils.PaginationParams) ([]correction, error) {
	rows, err := r.querier(ctx).Query(ctx, `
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

func (r Repository) revoke(ctx context.Context, admin, id uuid.UUID, reason string) error {
	var ignored int
	return r.querier(ctx).QueryRow(ctx, `
        WITH updated AS (
            UPDATE course_certificates SET status='revoked' WHERE id=$1 AND status='issued' RETURNING id
        )
        INSERT INTO certificate_audit(certificate_id,actor_id,action,reason)
        SELECT id,$2,'revoke',$3 FROM updated RETURNING 1
    `, id, admin, strings.TrimSpace(reason)).Scan(&ignored)
}

func (r Repository) lockPendingCorrection(ctx context.Context, certID uuid.UUID) (pendingCorrection, error) {
	var pc pendingCorrection
	err := r.querier(ctx).QueryRow(ctx, `
        SELECT req.id,req.requested_name,cert.user_id FROM certificate_corrections req
        JOIN course_certificates cert ON cert.id=req.certificate_id
        WHERE cert.id=$1 AND cert.status='issued' AND req.status='pending'
        FOR UPDATE OF req, cert
    `, certID).Scan(&pc.RequestID, &pc.RequestedName, &pc.UserID)
	return pc, err
}

func (r Repository) approveCorrection(ctx context.Context, requestID uuid.UUID) error {
	_, err := r.querier(ctx).Exec(ctx, "UPDATE certificate_corrections SET status='approved' WHERE id=$1", requestID)
	return err
}

func (r Repository) recordAudit(ctx context.Context, certID, actorID uuid.UUID, action, reason string) error {
	_, err := r.querier(ctx).Exec(ctx, `
        INSERT INTO certificate_audit(certificate_id,actor_id,action,reason) VALUES($1,$2,$3,$4)
    `, certID, actorID, action, reason)
	return err
}
