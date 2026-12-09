package kotoba

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type memoryStorage struct {
	enabled              bool
	uploadErr, deleteErr error
	uploads, deletes     []string
}

func (s *memoryStorage) Enabled() bool { return s.enabled }
func (s *memoryStorage) Upload(ctx context.Context, bucket, path, mime string, r io.Reader) error {
	s.uploads = append(s.uploads, bucket+"/"+path)
	_, _ = io.Copy(io.Discard, r)
	return s.uploadErr
}
func (s *memoryStorage) Delete(ctx context.Context, bucket, path string) error {
	s.deletes = append(s.deletes, bucket+"/"+path)
	return s.deleteErr
}
func (s *memoryStorage) PublicURL(bucket, path string) string {
	if bucket == "" || path == "" {
		return ""
	}
	return "https://storage.test/storage/v1/object/public/" + bucket + "/" + path
}

type transactionStub struct{ err error }

func (t transactionStub) Exec(ctx context.Context, fn func(pgx.Tx) error) error {
	if t.err != nil {
		return t.err
	}
	return fn(nil)
}

type repositoryStub struct {
	Repository
	inserted            []Media
	ready               []uuid.UUID
	insertErr, readyErr error
	claims              []Media
	completed           []uuid.UUID
	retries             []time.Time
	version             int64
	lockErr             error
	medias              map[uuid.UUID]Media
	knownWords          map[uuid.UUID]bool
	saved               bool
	topic               Topic
	getErr              error
	scheduled           []uuid.UUID
}

func (r *repositoryStub) UseTx(pgx.Tx) Repository { return r }
func (r *repositoryStub) InsertMedia(ctx context.Context, m Media) error {
	if r.insertErr != nil {
		return r.insertErr
	}
	r.inserted = append(r.inserted, m)
	return nil
}
func (r *repositoryStub) ReadyMedia(ctx context.Context, id uuid.UUID) error {
	r.ready = append(r.ready, id)
	return r.readyErr
}
func (r *repositoryStub) ClaimCleanup(context.Context, time.Time) (Media, error) {
	if len(r.claims) == 0 {
		return Media{}, ErrNotFound
	}
	m := r.claims[0]
	r.claims = r.claims[1:]
	return m, nil
}
func (r *repositoryStub) CompleteCleanup(ctx context.Context, id uuid.UUID) error {
	r.completed = append(r.completed, id)
	return nil
}
func (r *repositoryStub) RetryCleanup(ctx context.Context, id uuid.UUID, at time.Time) error {
	r.retries = append(r.retries, at)
	return nil
}
func (r *repositoryStub) LockTopic(context.Context, uuid.UUID) (int64, error) {
	return r.version, r.lockErr
}
func (r *repositoryStub) TopicMedia(context.Context, uuid.UUID) ([]uuid.UUID, error) { return nil, nil }
func (r *repositoryStub) VocabularyIDs(context.Context, uuid.UUID) (map[uuid.UUID]bool, error) {
	return r.knownWords, nil
}
func (r *repositoryStub) LockMedia(ctx context.Context, id uuid.UUID) (Media, error) {
	m, ok := r.medias[id]
	if !ok {
		return m, ErrNotFound
	}
	return m, nil
}
func (r *repositoryStub) Save(context.Context, uuid.UUID, TopicInput, bool) error {
	r.saved = true
	return nil
}
func (r *repositoryStub) ScheduleUnused(ctx context.Context, ids []uuid.UUID) error {
	r.scheduled = ids
	return nil
}
func (r *repositoryStub) Get(context.Context, uuid.UUID, bool) (Topic, error) {
	return r.topic, r.getErr
}

func TestUploadLifecycle(t *testing.T) {
	failure := errors.New("injected failure")
	for _, tc := range []struct {
		name                                 string
		enabled                              bool
		insertErr, uploadErr, readyErr, want error
	}{
		{name: "success", enabled: true},
		{name: "disabled", want: ErrUnavailable},
		{name: "db before upload", enabled: true, insertErr: failure, want: failure},
		{name: "upload failure", enabled: true, uploadErr: failure, want: ErrStorage},
		{name: "db after upload", enabled: true, readyErr: failure, want: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &repositoryStub{insertErr: tc.insertErr, readyErr: tc.readyErr}
			storage := &memoryStorage{enabled: tc.enabled, uploadErr: tc.uploadErr}
			svc := NewService(transactionStub{}, repo, storage, "covers")
			m, err := svc.Upload(context.Background(), uuid.New(), "cover", "x.png", "image/png", bytes.NewReader(pngFixture(t)))
			if !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
			if tc.want == nil && (m.URL == "" || m.Status != "ready" || len(repo.ready) != 1) {
				t.Fatalf("incomplete upload: %+v", m)
			}
			if (tc.insertErr != nil || !tc.enabled) && len(storage.uploads) != 0 {
				t.Fatal("uploaded before durable metadata")
			}
			if tc.uploadErr != nil && (len(repo.inserted) != 1 || len(repo.ready) != 0 || len(storage.deletes) != 0) {
				t.Fatal("ambiguous upload must remain pending for later cleanup")
			}
		})
	}
}
func TestSaveRejectsStaleAndInvalidReferences(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*repositoryStub, *TopicInput)
		want  error
		field string
	}{
		{name: "stale version", setup: func(r *repositoryStub, in *TopicInput) { r.version = 2 }, want: ErrConflict},
		{name: "foreign word", setup: func(r *repositoryStub, in *TopicInput) { id := uuid.New(); in.Vocabulary[0].ID = &id }, field: "vocabulary.0.id"},
		{name: "missing cover", setup: func(r *repositoryStub, in *TopicInput) { r.medias = nil }, field: "cover_media_id"},
		{name: "pending cover", setup: func(r *repositoryStub, in *TopicInput) {
			r.medias[in.CoverMediaID] = Media{Kind: "cover", Status: "uploading"}
		}, field: "cover_media_id"},
		{name: "claimed cover", setup: func(r *repositoryStub, in *TopicInput) {
			r.medias[in.CoverMediaID] = Media{Kind: "cover", Status: "deleting"}
		}, field: "cover_media_id"},
		{name: "success", setup: func(r *repositoryStub, in *TopicInput) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := validInput()
			in.Version = 1
			repo := &repositoryStub{version: 1, medias: map[uuid.UUID]Media{in.CoverMediaID: {Kind: "cover", Status: "ready"}}}
			tc.setup(repo, &in)
			svc := NewService(transactionStub{}, repo, &memoryStorage{}, "covers")
			_, err := svc.Save(context.Background(), uuid.New(), in)
			if tc.field != "" {
				var fields FieldErrors
				if !errors.As(err, &fields) || fields[tc.field] == "" {
					t.Fatalf("want %s: %v", tc.field, err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
			if (tc.field != "" || tc.want != nil) && repo.saved {
				t.Fatal("invalid input reached write")
			}
		})
	}
}
func TestCleanupRetryAndRestart(t *testing.T) {
	now := time.Now()
	id := uuid.New()
	repo := &repositoryStub{claims: []Media{{ID: id, Bucket: "covers", ObjectPath: "id.png", Attempts: 1}}}
	storage := &memoryStorage{enabled: true, deleteErr: errors.New("temporary failure")}
	svc := NewService(transactionStub{}, repo, storage, "covers")
	if err := svc.Cleanup(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if len(repo.completed) != 0 || len(repo.retries) != 1 || repo.retries[0].Sub(now.Add(CleanupInterval)) < 0 || repo.retries[0].Sub(now.Add(CleanupInterval)) > time.Second {
		t.Fatal("failed deletion was not retained for retry")
	}
	// A fresh service instance recovers the persisted claim after its lease.
	repo.claims = []Media{{ID: id, Bucket: "covers", ObjectPath: "id.png", Attempts: 2}}
	storage.deleteErr = nil
	if err := NewService(transactionStub{}, repo, storage, "covers").Cleanup(context.Background(), now.Add(CleanupInterval)); err != nil {
		t.Fatal(err)
	}
	if len(repo.completed) != 1 || repo.completed[0] != id {
		t.Fatal("restart did not complete cleanup")
	}
}
func TestStudentProjection(t *testing.T) {
	id := uuid.New()
	active, visible, version := true, true, int64(1)
	topic := Topic{CoverMediaID: &id, IsActive: &active, IsVisible: &visible, Version: &version, CoverBucket: "covers", CoverPath: "id.png", Vocabulary: []Vocabulary{{ID: id, OrderIndex: 1}}}
	svc := NewService(nil, nil, &memoryStorage{enabled: true}, "covers")
	topics := []Topic{topic}
	if err := svc.present(topics, false); err != nil {
		t.Fatal(err)
	}
	topic = topics[0]
	if topic.CoverMediaID != nil || topic.IsActive != nil || topic.IsVisible != nil || topic.Version != nil {
		t.Fatal("admin metadata leaked to student")
	}
	if topic.CoverURL != "https://storage.test/storage/v1/object/public/covers/id.png" {
		t.Fatalf("unexpected cover public URL: %s", topic.CoverURL)
	}
	if topic.MediaURLsExpiresAt != nil {
		t.Fatal("public URLs must not advertise expiry")
	}
}

func TestPresentRequiresStorageWhenMediaExists(t *testing.T) {
	svc := NewService(nil, nil, &memoryStorage{enabled: false}, "covers")
	topics := []Topic{{CoverBucket: "covers", CoverPath: "id.png"}}
	if err := svc.present(topics, false); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable when storage disabled, got %v", err)
	}
	if err := svc.present([]Topic{{Title: "no media"}}, false); err != nil {
		t.Fatalf("topics without media must not require storage: %v", err)
	}
}

func TestUnavailableTopicChecksAccessFirst(t *testing.T) {
	storage := &memoryStorage{enabled: true}
	repo := &repositoryStub{getErr: ErrNotFound}
	svc := NewService(nil, repo, storage, "covers")
	if _, err := svc.Detail(context.Background(), uuid.New(), false); !errors.Is(err, ErrNotFound) {
		t.Fatal("access must be checked before presenting")
	}
}

type kotobaSpyRow struct {
	err error
}

func (r kotobaSpyRow) Scan(...any) error { return r.err }

type kotobaSpyRows struct {
	pgx.Rows
}

func (kotobaSpyRows) Close()        {}
func (kotobaSpyRows) Err() error    { return nil }
func (kotobaSpyRows) Next() bool    { return false }

type kotobaSpyQuerier struct {
	queries []string
}

func (q *kotobaSpyQuerier) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (q *kotobaSpyQuerier) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	q.queries = append(q.queries, sql)
	return kotobaSpyRows{}, nil
}
func (q *kotobaSpyQuerier) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	q.queries = append(q.queries, sql)
	return kotobaSpyRow{err: pgx.ErrNoRows}
}

func TestRepositoryEnforcesLevelIsActiveForNonAdminOnly(t *testing.T) {
	spy := &kotobaSpyQuerier{}
	repo := &dbRepository{q: spy}
	ctx := context.Background()

	if _, _, err := repo.ListPaginated(ctx, Filter{Sort: "order"}, false); err != nil {
		t.Fatalf("student ListPaginated error = %v", err)
	}
	if _, _, err := repo.ListPaginated(ctx, Filter{Sort: "order"}, true); err != nil {
		t.Fatalf("admin ListPaginated error = %v", err)
	}
	if _, err := repo.Get(ctx, uuid.New(), false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("student Get expected ErrNotFound, got %v", err)
	}
	if _, err := repo.Get(ctx, uuid.New(), true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("admin Get expected ErrNotFound, got %v", err)
	}

	if len(spy.queries) != 4 {
		t.Fatalf("expected 4 SQL queries, got %d", len(spy.queries))
	}
	for i, sql := range spy.queries {
		if !strings.Contains(sql, "l.is_active") {
			t.Fatalf("query[%d] missing l.is_active check for ($1/$2 OR ...): %s", i, sql)
		}
	}
}
