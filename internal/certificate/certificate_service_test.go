package certificate

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"nihon-no-hikari-api/internal/testdb"
	"nihon-no-hikari-api/pkg/db"
)

func TestCertificatePDFRendersBilingualName(t *testing.T) {
	now := time.Now().UTC()
	code := newCode(now)
	if !validCode.MatchString(code) {
		t.Fatalf("invalid generated code: %s", code)
	}
	d := Document{Code: code, Recipient: "Muhammad Rizky 山田太郎 " + strings.Repeat("A", 80),
		Title: "Japanese Language N4 Preparation 日本語N4対策", CompletedAt: now, IssuedAt: &now}
	content, err := renderPDF(d, "https://gakkobit.example/verify/"+code, false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(content, []byte("%PDF-")) || !bytes.Contains(content, []byte("/FontFile2")) ||
		!bytes.Contains(content, []byte("/Subtype /Image")) || len(content) > 2_000_000 {
		t.Fatalf("expected a PDF with embedded font and QR, got %d bytes", len(content))
	}
	preview, err := renderPDF(d, "", true)
	if err != nil || bytes.Count(preview, []byte("/Subtype /Image")) >= bytes.Count(content, []byte("/Subtype /Image")) {
		t.Fatalf("preview should render without a QR code: %v", err)
	}
}

func TestCompletionAndConcurrentIssuance(t *testing.T) {
	pool := testdb.New(t, 39)
	ctx := context.Background()
	user, course, required, optional := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users(id,email,display_name) VALUES($1,'certificate@example.test','Display')", user)
	exec("INSERT INTO courses(id,level_id,slug,title,is_published) SELECT $1,id,'phase4-n5','N5 Course',true FROM levels WHERE code='N5'", course)
	exec("INSERT INTO modules(id,course_id,slug,title,is_published,is_mandatory,order_index) VALUES($1,$3,'required','Required',true,true,1),($2,$3,'optional','Optional',true,false,2)", required, optional, course)
	repo := NewRepository(pool)
	svc := NewService(db.NewTx(pool), repo, "https://gakkobit.example")
	input := IssueInput{CourseID: course, Recipient: "山田 太郎", Confirmed: true, Consent: true}
	if _, err := svc.issue(ctx, user, input); !errors.Is(err, errLocked) {
		t.Fatalf("before completion: %v", err)
	}
	exec("INSERT INTO user_module_progress(user_id,module_id,status,completed_at) VALUES($1,$2,'completed',clock_timestamp())", user, required)
	var wg sync.WaitGroup
	items := make(chan Document, 2)
	for range 2 {
		wg.Go(func() {
			d, err := svc.issue(ctx, user, input)
			if err != nil {
				t.Error(err)
			}
			items <- d
		})
	}
	wg.Wait()
	first, second := <-items, <-items
	if first.ID == uuid.Nil || first.ID != second.ID {
		t.Fatalf("duplicate issuance: %s %s", first.ID, second.ID)
	}
	if first.Assessment != nil {
		t.Fatal("course without finals reported an assessment pass")
	}
	if _, err := repo.verification(ctx, first.Code); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("pending code was visible: %v", err)
	}

	now := time.Now().UTC()
	first.IssuedAt = &now
	pdf, err := renderPDF(first, "https://gakkobit.example/verify/"+first.Code, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.NewTx(pool).WithinTx(ctx, func(txCtx context.Context) error {
		return repo.complete(txCtx, first, certificateBlob{Data: pdf, Checksum: checksum(pdf)}, now)
	}); err != nil {
		t.Fatal(err)
	}
	v, err := repo.verification(ctx, first.Code)
	if err != nil || !v.Valid || v.Recipient != input.Recipient {
		t.Fatalf("invalid verification: %+v %v", v, err)
	}
	if _, err := repo.download(ctx, uuid.New(), first.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("another user accessed PDF: %v", err)
	}
	if err := repo.revoke(ctx, user, first.ID, "Audit test"); err != nil {
		t.Fatal(err)
	}
	v, err = repo.verification(ctx, first.Code)
	if err != nil || v.Valid || v.Recipient != "" || v.Status != "revoked" {
		t.Fatalf("revoked verification: %+v %v", v, err)
	}
	if _, err := svc.issue(ctx, user, input); !errors.Is(err, errConflict) {
		t.Fatalf("revoked certificate was issuable: %v", err)
	}
}
