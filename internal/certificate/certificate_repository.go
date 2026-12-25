package certificate

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/pkg/db"
)

type Repository struct{ q db.Querier }

func NewRepository(q db.Querier) Repository { return Repository{q: q} }

func (r Repository) querier(ctx context.Context) db.Querier {
	return db.GetQuerier(ctx, r.q)
}

const documentColumns = "id,course_id,certificate_code,recipient_name,course_title,level_code,assessment_passed,completed_at,issued_at,status"

func scanDocument(row pgx.Row) (Document, error) {
	var d Document
	err := row.Scan(&d.ID, &d.CourseID, &d.Code, &d.Recipient, &d.Title, &d.Level, &d.Assessment, &d.CompletedAt, &d.IssuedAt, &d.Status)
	return d, err
}

func (r Repository) eligibility(ctx context.Context, user, course uuid.UUID) (Eligibility, error) {
	var e Eligibility
	err := r.querier(ctx).QueryRow(ctx, `
        SELECT cc.user_id IS NOT NULL,coalesce(cc.course_title,c.title),
            coalesce(cert.status,CASE WHEN cc.user_id IS NULL THEN 'locked' ELSE 'available' END),cert.id
        FROM courses c
        LEFT JOIN course_completions cc ON cc.course_id=c.id AND cc.user_id=$1
        LEFT JOIN LATERAL (
            SELECT id,status FROM course_certificates
            WHERE course_id=c.id AND user_id=$1
            ORDER BY (status='issued') DESC, created_at DESC LIMIT 1
        ) cert ON true
        WHERE c.id=$2 AND (c.is_published OR cc.user_id IS NOT NULL)
    `, user, course).Scan(&e.Eligible, &e.CourseTitle, &e.Status, &e.CertificateID)
	return e, err
}

func (r Repository) refreshCompletion(ctx context.Context, user, course uuid.UUID) error {
	_, err := r.querier(ctx).Exec(ctx, `SELECT record_course_completion($1,$2)`, user, course)
	return err
}

func (r Repository) completion(ctx context.Context, user, course uuid.UUID) (Document, error) {
	var d Document
	d.CourseID = course
	err := r.querier(ctx).QueryRow(ctx, `
        SELECT course_title,level_code,assessment_passed,completed_at
        FROM course_completions WHERE user_id=$1 AND course_id=$2
    `, user, course).Scan(&d.Title, &d.Level, &d.Assessment, &d.CompletedAt)
	return d, err
}

func (r Repository) lockOwner(ctx context.Context, user, course uuid.UUID) error {
	_, err := r.querier(ctx).Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text || $2::text,32))`, user, course)
	return err
}

func (r Repository) current(ctx context.Context, user, course uuid.UUID) (Document, error) {
	return scanDocument(r.querier(ctx).QueryRow(ctx, "SELECT "+documentColumns+`
        FROM course_certificates WHERE user_id=$1 AND course_id=$2
        ORDER BY (status='issued') DESC,created_at DESC LIMIT 1
    `, user, course))
}

func (r Repository) insert(ctx context.Context, user uuid.UUID, d Document, old *uuid.UUID) (Document, error) {
	return scanDocument(r.querier(ctx).QueryRow(ctx, `
        INSERT INTO course_certificates(user_id,course_id,certificate_code,recipient_name,course_title,level_code,assessment_passed,completed_at,status,supersedes_id)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8,'generating',$9)
        ON CONFLICT(certificate_code) DO NOTHING RETURNING `+documentColumns, user, d.CourseID, d.Code, d.Recipient, d.Title, d.Level, d.Assessment, d.CompletedAt, old))
}

func (r Repository) list(ctx context.Context, user uuid.UUID) ([]Document, error) {
	rows, err := r.querier(ctx).Query(ctx, "SELECT "+documentColumns+" FROM course_certificates WHERE user_id=$1 ORDER BY created_at DESC", user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	docs := []Document{}
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}

func (r Repository) available(ctx context.Context, user uuid.UUID) ([]AvailableCourse, error) {
	rows, err := r.querier(ctx).Query(ctx, `
		SELECT c.course_id,c.course_title,c.completed_at
		FROM course_completions c WHERE c.user_id=$1 AND NOT EXISTS (
		    SELECT FROM course_certificates cert WHERE cert.user_id=c.user_id AND cert.course_id=c.course_id
		) ORDER BY c.completed_at DESC
	`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AvailableCourse{}
	for rows.Next() {
		var item AvailableCourse
		if err := rows.Scan(&item.CourseID, &item.Title, &item.CompletedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r Repository) owned(ctx context.Context, user, id uuid.UUID) (Document, error) {
	return scanDocument(r.querier(ctx).QueryRow(ctx, "SELECT "+documentColumns+" FROM course_certificates WHERE user_id=$1 AND id=$2", user, id))
}

func (r Repository) verification(ctx context.Context, code string) (Verification, error) {
	d, err := scanDocument(r.querier(ctx).QueryRow(ctx, "SELECT "+documentColumns+`
        FROM course_certificates WHERE certificate_code=$1 AND status IN ('issued','revoked','superseded')
    `, code))
	if err != nil {
		return Verification{}, err
	}
	v := Verification{Code: code, Status: d.Status, Valid: d.Status == "issued", Issuer: "Gakkobit"}
	if v.Valid {
		v.Recipient, v.Title, v.Level, v.Assessment = d.Recipient, d.Title, d.Level, d.Assessment
		v.CompletedAt, v.IssuedAt = &d.CompletedAt, d.IssuedAt
	}
	return v, nil
}

func (r Repository) download(ctx context.Context, user, id uuid.UUID) (certificateBlob, error) {
	var blob certificateBlob
	err := r.querier(ctx).QueryRow(ctx,
		"SELECT pdf,pdf_bucket,pdf_path,pdf_sha256 FROM course_certificates WHERE user_id=$1 AND id=$2 AND status='issued'", user, id).
		Scan(&blob.Data, &blob.Bucket, &blob.Path, &blob.Checksum)
	return blob, err
}

func (r Repository) retry(ctx context.Context, user, id uuid.UUID) (Document, error) {
	return scanDocument(r.querier(ctx).QueryRow(ctx, `
        UPDATE course_certificates SET status='generating'
        WHERE id=$1 AND user_id=$2 AND status='failed' RETURNING `+documentColumns, id, user))
}

func (r Repository) pending(ctx context.Context) (Document, error) {
	return scanDocument(r.querier(ctx).QueryRow(ctx, "SELECT "+documentColumns+`
        FROM course_certificates WHERE status='generating'
        ORDER BY created_at LIMIT 1
    `))
}

func (r Repository) complete(ctx context.Context, d Document, blob certificateBlob, issued time.Time) error {
	var previous *uuid.UUID
	err := r.querier(ctx).QueryRow(ctx, "SELECT supersedes_id FROM course_certificates WHERE id=$1 AND status='generating' FOR UPDATE", d.ID).Scan(&previous)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if previous != nil {
		result, err := r.querier(ctx).Exec(ctx, "UPDATE course_certificates SET status='superseded' WHERE id=$1 AND status='issued'", *previous)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			_, err = r.querier(ctx).Exec(ctx, "UPDATE course_certificates SET status='revoked' WHERE id=$1", d.ID)
			return err
		}
	}
	_, err = r.querier(ctx).Exec(ctx, `
        UPDATE course_certificates SET status='issued',issued_at=$2,pdf=$3,pdf_sha256=$4,pdf_bucket=$5,pdf_path=$6 WHERE id=$1 AND status='generating'
    `, d.ID, issued, blob.Data, blob.Checksum, blob.Bucket, blob.Path)
	return err
}

func (r Repository) fail(ctx context.Context, id uuid.UUID) error {
	_, err := r.querier(ctx).Exec(ctx, "UPDATE course_certificates SET status='failed' WHERE id=$1 AND status='generating'", id)
	return err
}
