package certificate

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/supabasestorage"
)

type Service struct {
	tx      db.TxManager
	repo    Repository
	baseURL string
	enabled bool
	storage *supabasestorage.Client
	bucket  string
}

func NewService(tx db.TxManager, repo Repository, baseURL string) *Service {
	return &Service{tx: tx, repo: repo, baseURL: strings.TrimRight(baseURL, "/"), enabled: true}
}

func (s *Service) ConfigureIssuance(enabled bool, storage *supabasestorage.Client, bucket string) {
	s.enabled, s.storage, s.bucket = enabled, storage, strings.TrimSpace(bucket)
}

var validCode = regexp.MustCompile(`^GKB-[0-9]{4}(-[0-9A-HJKMNP-TV-Z]{4}){4}$`)
var alphabet = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

func newCode(now time.Time) string {
	var entropy [10]byte
	rand.Read(entropy[:])
	raw := alphabet.EncodeToString(entropy[:])
	return fmt.Sprintf("GKB-%04d-%s-%s-%s-%s", now.Year(), raw[:4], raw[4:8], raw[8:12], raw[12:])
}

func recipientName(value string) (string, error) {
	name := norm.NFC.String(strings.TrimSpace(value))
	if !utf8.ValidString(value) || name == "" || utf8.RuneCountInString(name) > 120 {
		return "", errInvalid
	}
	for _, ch := range name {
		if unicode.IsControl(ch) || unicode.In(ch, unicode.Cf) || ch > 0xffff {
			return "", errInvalid
		}
	}
	return name, nil
}

func (s *Service) preview(ctx context.Context, user uuid.UUID, input IssueInput) ([]byte, error) {
	if !s.enabled {
		return nil, errDisabled
	}
	name, err := recipientName(input.Recipient)
	if err != nil || input.CourseID == uuid.Nil {
		return nil, errInvalid
	}
	if err = s.repo.refreshCompletion(ctx, user, input.CourseID); err != nil {
		return nil, err
	}
	d, err := s.repo.completion(ctx, user, input.CourseID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errLocked
	}
	if err != nil {
		return nil, err
	}
	d.Recipient = name
	return renderPDF(d, "", true)
}

func (s *Service) issue(ctx context.Context, user uuid.UUID, input IssueInput) (Document, error) {
	if !s.enabled {
		return Document{}, errDisabled
	}
	name, err := recipientName(input.Recipient)
	if err != nil || !input.Confirmed || !input.Consent || input.CourseID == uuid.Nil {
		return Document{}, errInvalid
	}
	var result Document
	err = s.tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.repo.lockOwner(ctx, user, input.CourseID); err != nil {
			return err
		}
		existing, err := s.repo.current(ctx, user, input.CourseID)
		if err == nil {
			if existing.Status == "revoked" || existing.Status == "superseded" {
				return errConflict
			}
			result = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := s.repo.refreshCompletion(ctx, user, input.CourseID); err != nil {
			return err
		}
		item, err := s.repo.completion(ctx, user, input.CourseID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errLocked
		}
		if err != nil {
			return err
		}
		item.Recipient = name
		result, err = insertWithCode(ctx, s.repo, user, item, nil)
		return err
	})
	return result, err
}

func insertWithCode(ctx context.Context, r Repository, user uuid.UUID, d Document, old *uuid.UUID) (Document, error) {
	for range 3 {
		d.Code = newCode(time.Now().UTC())
		item, err := r.insert(ctx, user, d, old)
		if !errors.Is(err, pgx.ErrNoRows) {
			return item, err
		}
	}
	return Document{}, errors.New("could not allocate certificate code")
}

func (s *Service) processNext(ctx context.Context) (bool, error) {
	itemCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	// Step 1: Read pending certificate without holding a DB transaction open during PDF/storage I/O.
	d, err := s.repo.pending(itemCtx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	// Step 2: CPU-heavy PDF rendering & remote Supabase Storage upload happen outside any DB transaction.
	issued := time.Now().UTC()
	d.IssuedAt = &issued
	data, renderErr := renderPDF(d, s.baseURL+"/verify/"+d.Code, false)
	var blob certificateBlob
	var persistErr error
	if renderErr == nil {
		blob, persistErr = s.persist(itemCtx, d, data)
	}

	// Step 3: Commit state transition atomically in a short DB transaction.
	commitCtx, stopCommit := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stopCommit()

	if renderErr != nil {
		slog.Error("certificate rendering failed", "id", d.ID, "error", renderErr)
		return true, s.repo.fail(commitCtx, d.ID)
	}
	if persistErr != nil {
		slog.Error("certificate storage failed", "id", d.ID, "error", persistErr)
		return true, s.repo.fail(commitCtx, d.ID)
	}

	return true, s.tx.WithinTx(commitCtx, func(txCtx context.Context) error {
		return s.repo.complete(txCtx, d, blob, issued)
	})
}

func (s *Service) RunWorker(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		processed, err := s.processNext(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("certificate worker", "error", err)
		}
		if processed && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
