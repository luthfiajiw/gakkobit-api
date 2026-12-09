package course

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"nihon-no-hikari-api/internal/course/model"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Embedding an unimplemented repository makes unexpected persistence calls fail.
type contentRepositoryStub struct {
	Repository
	active        Repository
	boundTx       pgx.Tx
	state         func(context.Context, string, uuid.UUID) (model.ContentState, error)
	draft         func(context.Context, string, uuid.UUID) (json.RawMessage, error)
	saveCore      func(context.Context, string, uuid.UUID, model.CoreInput, bool) error
	saveDraft     func(context.Context, string, uuid.UUID, json.RawMessage) error
	deleteDraft   func(context.Context, string, uuid.UUID) error
	published     func(context.Context, string, uuid.UUID, bool) error
	history       func(context.Context, string, uuid.UUID) (bool, error)
	deleteContent func(context.Context, string, uuid.UUID) (bool, error)
	archive       func(context.Context, string, uuid.UUID) error
	siblings      func(context.Context, string, uuid.UUID) ([]uuid.UUID, error)
	order         func(context.Context, string, model.ReorderRequest) error
	prerequisites func(context.Context, string, uuid.UUID, []uuid.UUID) (int, bool, error)
	level             func(context.Context, uuid.UUID) (model.Level, error)
	levels            func(context.Context) ([]model.Level, error)
	activeLevels      func(context.Context) ([]model.Level, error)
	createLevel       func(context.Context, uuid.UUID, model.LevelInput) (model.Level, error)
	updateLevel       func(context.Context, uuid.UUID, model.LevelInput) (model.Level, error)
	updateLevelStatus func(context.Context, uuid.UUID, bool) (model.Level, error)
	deleteLevel       func(context.Context, uuid.UUID) error
}

type transactionToken struct{ pgx.Tx }

type transactionRunnerStub struct {
	tx        pgx.Tx
	calls     int
	beginErr  error
	commitErr error
}

func (r *transactionRunnerStub) Exec(ctx context.Context, fn func(pgx.Tx) error) error {
	r.calls++
	if r.beginErr != nil {
		return r.beginErr
	}
	if err := fn(r.tx); err != nil {
		return err
	}
	return r.commitErr
}

func newStubService(repository Repository) Service {
	return NewService(&transactionRunnerStub{}, repository, nil)
}

func (r *contentRepositoryStub) UseTx(tx pgx.Tx) Repository {
	r.boundTx = tx
	if r.active != nil {
		return r.active
	}
	return r
}

func (r *contentRepositoryStub) ContentState(c context.Context, k string, id uuid.UUID) (model.ContentState, error) {
	return r.state(c, k, id)
}

func (r *contentRepositoryStub) Draft(c context.Context, k string, id uuid.UUID) (json.RawMessage, error) {
	return r.draft(c, k, id)
}

func (r *contentRepositoryStub) SaveDraft(c context.Context, k string, id uuid.UUID, v json.RawMessage) error {
	return r.saveDraft(c, k, id, v)
}

func (r *contentRepositoryStub) DeleteDraft(c context.Context, k string, id uuid.UUID) error {
	return r.deleteDraft(c, k, id)
}

func (r *contentRepositoryStub) SetPublished(c context.Context, k string, id uuid.UUID, b bool) error {
	return r.published(c, k, id, b)
}

func (r *contentRepositoryStub) HasHistory(c context.Context, k string, id uuid.UUID) (bool, error) {
	return r.history(c, k, id)
}

func (r *contentRepositoryStub) DeleteContent(c context.Context, k string, id uuid.UUID) (bool, error) {
	return r.deleteContent(c, k, id)
}

func (r *contentRepositoryStub) Archive(c context.Context, k string, id uuid.UUID) error {
	return r.archive(c, k, id)
}

func (r *contentRepositoryStub) SaveCore(c context.Context, k string, id uuid.UUID, v model.CoreInput, b bool) error {
	return r.saveCore(c, k, id, v, b)
}

func (r *contentRepositoryStub) LockSiblings(c context.Context, k string, id uuid.UUID) ([]uuid.UUID, error) {
	return r.siblings(c, k, id)
}

func (r *contentRepositoryStub) ApplyOrder(c context.Context, k string, v model.ReorderRequest) error {
	return r.order(c, k, v)
}

func (r *contentRepositoryStub) Levels(ctx context.Context) ([]model.Level, error) {
	if r.levels != nil {
		return r.levels(ctx)
	}
	return nil, errors.New("unexpected Levels call")
}

func (r *contentRepositoryStub) ActiveLevels(ctx context.Context) ([]model.Level, error) {
	if r.activeLevels != nil {
		return r.activeLevels(ctx)
	}
	return nil, errors.New("unexpected ActiveLevels call")
}

func (r *contentRepositoryStub) UpdateLevelStatus(ctx context.Context, id uuid.UUID, isActive bool) (model.Level, error) {
	if r.updateLevelStatus != nil {
		return r.updateLevelStatus(ctx, id, isActive)
	}
	return model.Level{}, errors.New("unexpected UpdateLevelStatus call")
}

func (r *contentRepositoryStub) Level(ctx context.Context, id uuid.UUID) (model.Level, error) {
	if r.level != nil {
		return r.level(ctx, id)
	}
	return model.Level{}, errors.New("unexpected Level call")
}

func (r *contentRepositoryStub) CreateLevel(ctx context.Context, id uuid.UUID, in model.LevelInput) (model.Level, error) {
	if r.createLevel != nil {
		return r.createLevel(ctx, id, in)
	}
	return model.Level{}, errors.New("unexpected CreateLevel call")
}

func (r *contentRepositoryStub) UpdateLevel(ctx context.Context, id uuid.UUID, in model.LevelInput) (model.Level, error) {
	if r.updateLevel != nil {
		return r.updateLevel(ctx, id, in)
	}
	return model.Level{}, errors.New("unexpected UpdateLevel call")
}

func (r *contentRepositoryStub) DeleteLevel(ctx context.Context, id uuid.UUID) error {
	if r.deleteLevel != nil {
		return r.deleteLevel(ctx, id)
	}
	return errors.New("unexpected DeleteLevel call")
}

func (r *contentRepositoryStub) PrerequisiteState(c context.Context, k string, id uuid.UUID, v []uuid.UUID) (int, bool, error) {
	return r.prerequisites(c, k, id, v)
}

func TestCoreUpdateSelectsLiveOrDraftStorage(t *testing.T) {
	for _, published := range []bool{false, true} {
		t.Run(fmt.Sprint(published), func(t *testing.T) {
			id := uuid.New()
			input := model.CoreInput{LevelID: uuid.New(), Slug: "course", Title: "Course"}
			active := &contentRepositoryStub{}
			active.state = func(context.Context, string, uuid.UUID) (model.ContentState, error) {
				return model.ContentState{Published: published}, nil
			}
			saved := false
			active.saveCore = func(_ context.Context, _ string, got uuid.UUID, v model.CoreInput, create bool) error {
				if published || create || got != id || v.Title != "Course" {
					t.Fatal("incorrect live update")
				}
				saved = true
				return nil
			}
			active.saveDraft = func(_ context.Context, _ string, got uuid.UUID, raw json.RawMessage) error {
				var v model.CoreInput
				if err := json.Unmarshal(raw, &v); err != nil {
					t.Fatal(err)
				}
				if !published || got != id || v.Title != "Course" {
					t.Fatal("incorrect draft update")
				}
				saved = true
				return nil
			}
			service := newStubService(&contentRepositoryStub{active: active})
			result, err := service.UpdateAdminContent(context.Background(), "course", id, input)
			if err != nil || !saved || result.Draft != published {
				t.Fatalf("%+v %v", result, err)
			}
		})
	}
}

func TestServiceValidationRunsBeforePersistence(t *testing.T) {
	_, err := NewService(nil, nil, nil).CreateAdminContent(context.Background(), "course", model.CoreInput{})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected input error: %v", err)
	}
}

func TestPublishCoreUsesTransactionRepositoryAndStopsOnFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			var calls []string
			injected := errors.New("storage failed")
			v := model.CoreInput{LevelID: uuid.New(), Slug: "course", Title: "Draft"}
			raw, _ := json.Marshal(v)
			active := &contentRepositoryStub{
				state: func(context.Context, string, uuid.UUID) (model.ContentState, error) {
					return model.ContentState{Published: true}, nil
				},
				draft: func(context.Context, string, uuid.UUID) (json.RawMessage, error) { return raw, nil },
				saveCore: func(context.Context, string, uuid.UUID, model.CoreInput, bool) error {
					calls = append(calls, "save")
					if fail {
						return injected
					}
					return nil
				},
				published:   func(context.Context, string, uuid.UUID, bool) error { calls = append(calls, "publish"); return nil },
				deleteDraft: func(context.Context, string, uuid.UUID) error { calls = append(calls, "delete draft"); return nil },
			}
			_, err := newStubService(&contentRepositoryStub{active: active}).PublishAdminContent(context.Background(), "course", uuid.New())
			if fail {
				if !errors.Is(err, injected) || fmt.Sprint(calls) != "[save]" {
					t.Fatalf("%v %v", calls, err)
				}
			} else if err != nil || fmt.Sprint(calls) != "[save publish delete draft]" {
				t.Fatalf("%v %v", calls, err)
			}
		})
	}
}

func TestRemoveSelectsArchiveForHistoryOrBlockingRelations(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		history, deleted, wantArchive bool
	}{
		{"history", true, false, true}, {"delete", false, true, false}, {"blocked relation", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var archived, cleaned bool
			active := &contentRepositoryStub{
				state:   func(context.Context, string, uuid.UUID) (model.ContentState, error) { return model.ContentState{}, nil },
				history: func(context.Context, string, uuid.UUID) (bool, error) { return tc.history, nil },
				deleteContent: func(context.Context, string, uuid.UUID) (bool, error) {
					if tc.history {
						t.Fatal("deleted used content")
					}
					return tc.deleted, nil
				},
				archive:     func(context.Context, string, uuid.UUID) error { archived = true; return nil },
				deleteDraft: func(context.Context, string, uuid.UUID) error { cleaned = true; return nil },
			}
			result, err := newStubService(&contentRepositoryStub{active: active}).RemoveAdminContent(context.Background(), "lesson", uuid.New())
			if err != nil || archived != tc.wantArchive || result.Archived != tc.wantArchive || !cleaned {
				t.Fatalf("%+v %v", result, err)
			}
		})
	}
}

func TestReorderRejectsChangedMembershipBeforeWriting(t *testing.T) {
	parent, a, b := uuid.New(), uuid.New(), uuid.New()
	for _, ids := range [][]uuid.UUID{{a}, {a, uuid.New()}, {b, a}} {
		applied := false
		active := &contentRepositoryStub{
			siblings: func(context.Context, string, uuid.UUID) ([]uuid.UUID, error) { return []uuid.UUID{a, b}, nil },
			order:    func(context.Context, string, model.ReorderRequest) error { applied = true; return nil },
		}
		_, err := newStubService(active).ReorderAdminContent(context.Background(), "module", model.ReorderRequest{ParentID: parent, OrderedIDs: ids})
		valid := len(ids) == 2 && ids[0] == b
		if valid {
			if err != nil || !applied {
				t.Fatalf("%v %v", ids, err)
			}
		} else if !errors.Is(err, ErrStaleOrder) || applied {
			t.Fatalf("%v %v", ids, err)
		}
	}
}

func TestPrerequisiteExistenceAndCycles(t *testing.T) {
	for _, tc := range []struct {
		count   int
		cycle   bool
		message string
	}{{0, false, "konten yang dipilih tidak ditemukan"}, {1, true, "hubungan prasyarat tidak boleh melingkar"}, {1, false, ""}} {
		active := &contentRepositoryStub{prerequisites: func(context.Context, string, uuid.UUID, []uuid.UUID) (int, bool, error) {
			return tc.count, tc.cycle, nil
		}}
		err := validatePrerequisites(context.Background(), active, "lesson", uuid.New(), []uuid.UUID{uuid.New()})
		if tc.message == "" {
			if err != nil {
				t.Fatal(err)
			}
		} else if !errors.Is(err, errInvalidPrerequisites) || err.Error() != "prasyarat tidak valid: "+tc.message {
			t.Fatal(err)
		}
	}
}

func TestServiceUsesInjectedTransactionRunner(t *testing.T) {
	token := &transactionToken{}
	runner := &transactionRunnerStub{tx: token}
	active := &contentRepositoryStub{}
	repository := &contentRepositoryStub{active: active}
	svc := NewService(runner, repository, nil).(*service)
	failure := errors.New("callback failed")
	err := svc.execTx(context.Background(), func(r ContentRepository) error {
		if r != active {
			t.Fatal("callback did not receive the transaction repository")
		}
		return failure
	})
	if !errors.Is(err, failure) || runner.calls != 1 || repository.boundTx != token {
		t.Fatalf("runner calls=%d transaction=%v error=%v", runner.calls, repository.boundTx, err)
	}
}

func TestServiceClassifiesSharedTransactionErrors(t *testing.T) {
	for _, commit := range []bool{false, true} {
		t.Run(fmt.Sprint(commit), func(t *testing.T) {
			original := &pgconn.PgError{Code: "23505"}
			runner := &transactionRunnerStub{}
			if commit {
				runner.commitErr = original
			} else {
				runner.beginErr = original
			}
			repository := &contentRepositoryStub{}
			called := false
			err := NewService(runner, repository, nil).(*service).execTx(context.Background(), func(ContentRepository) error { called = true; return nil })
			if !errors.Is(err, ErrConflict) || !errors.Is(err, original) || called != commit {
				t.Fatalf("called=%t error=%v", called, err)
			}
		})
	}
}

func TestLevelCRUDValidationAndOperations(t *testing.T) {
	ctx := context.Background()
	levelID := uuid.New()
	order := int64(1)
	price := int64(49000)
	desc := "Level pemula"

	// 1. Validation tests
	for _, tc := range []struct {
		name    string
		input   model.LevelInput
		wantErr string
	}{
		{"empty code", model.LevelInput{Code: "", Name: "JLPT N5", OrderIndex: &order, Price: &price}, "kode level harus diisi dan maksimal 8 karakter"},
		{"long code", model.LevelInput{Code: "TOOLONGCODE", Name: "JLPT N5", OrderIndex: &order, Price: &price}, "kode level harus diisi dan maksimal 8 karakter"},
		{"empty name", model.LevelInput{Code: "N5", Name: "", OrderIndex: &order, Price: &price}, "nama level harus diisi dan maksimal 100 karakter"},
		{"missing order", model.LevelInput{Code: "N5", Name: "JLPT N5", Price: &price}, "urutan level harus antara 0 dan 32767"},
		{"invalid order", model.LevelInput{Code: "N5", Name: "JLPT N5", OrderIndex: func() *int64 { i := int64(-1); return &i }(), Price: &price}, "urutan level harus antara 0 dan 32767"},
		{"missing price", model.LevelInput{Code: "N5", Name: "JLPT N5", OrderIndex: &order}, "harga level harus antara 0 dan 100000000"},
		{"negative price", model.LevelInput{Code: "N5", Name: "JLPT N5", OrderIndex: &order, Price: func() *int64 { i := int64(-50); return &i }()}, "harga level harus antara 0 dan 100000000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newStubService(&contentRepositoryStub{})
			_, err := svc.CreateAdminLevel(ctx, tc.input)
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("got %v, want %s", err, tc.wantErr)
			}
		})
	}

	// 2. Successful operations
	repo := &contentRepositoryStub{
		level: func(_ context.Context, id uuid.UUID) (model.Level, error) {
			if id != levelID {
				t.Fatalf("unexpected id %v", id)
			}
			return model.Level{ID: levelID, Code: "N5", Name: "JLPT N5", Description: &desc, OrderIndex: 1, Price: 49000, Points: []string{"Point 1"}}, nil
		},
		createLevel: func(_ context.Context, id uuid.UUID, in model.LevelInput) (model.Level, error) {
			if in.Code != "N5" || len(in.Points) != 1 {
				t.Fatalf("unexpected input %+v", in)
			}
			return model.Level{ID: id, Code: in.Code, Name: in.Name, Description: in.Description, OrderIndex: int16(*in.OrderIndex), Price: int32(*in.Price), Points: in.Points}, nil
		},
		updateLevel: func(_ context.Context, id uuid.UUID, in model.LevelInput) (model.Level, error) {
			if id != levelID || in.Code != "N5" {
				t.Fatalf("unexpected update %+v", in)
			}
			return model.Level{ID: id, Code: in.Code, Name: in.Name, OrderIndex: int16(*in.OrderIndex), Price: int32(*in.Price), Points: in.Points}, nil
		},
		deleteLevel: func(_ context.Context, id uuid.UUID) error {
			if id != levelID {
				t.Fatalf("unexpected id %v", id)
			}
			return nil
		},
	}

	svc := newStubService(repo)

	// Detail
	detail, err := svc.AdminLevelDetail(ctx, levelID)
	if err != nil || detail.Data.Code != "N5" || len(detail.Data.Points) != 1 {
		t.Fatalf("detail failed: %v, %+v", err, detail)
	}

	// Create
	created, err := svc.CreateAdminLevel(ctx, model.LevelInput{
		Code:       "N5",
		Name:       "JLPT N5",
		OrderIndex: &order,
		Price:      &price,
		Points:     []string{"Point 1"},
	})
	if err != nil || created.Data.Code != "N5" || created.Data.Price != 49000 {
		t.Fatalf("create failed: %v, %+v", err, created)
	}

	// Update
	updated, err := svc.UpdateAdminLevel(ctx, levelID, model.LevelInput{
		Code:       "N5",
		Name:       "JLPT N5 Updated",
		OrderIndex: &order,
		Price:      &price,
		Points:     []string{"Point 1", "Point 2"},
	})
	if err != nil || updated.Data.Name != "JLPT N5 Updated" {
		t.Fatalf("update failed: %v, %+v", err, updated)
	}

	// Delete
	delRes, err := svc.DeleteAdminLevel(ctx, levelID)
	if err != nil || !delRes.Success {
		t.Fatalf("delete failed: %v, %+v", err, delRes)
	}
}

func TestPublicLevelsUsesActiveLevelsAndStatusToggle(t *testing.T) {
	ctx := context.Background()
	levelID := uuid.New()
	activeCalled := false
	levelsCalled := false

	repo := &contentRepositoryStub{
		levels: func(context.Context) ([]model.Level, error) {
			levelsCalled = true
			return []model.Level{
				{ID: levelID, Code: "N5", Name: "JLPT N5", IsActive: true},
				{ID: uuid.New(), Code: "N4", Name: "JLPT N4", IsActive: false},
			}, nil
		},
		activeLevels: func(context.Context) ([]model.Level, error) {
			activeCalled = true
			return []model.Level{
				{ID: levelID, Code: "N5", Name: "JLPT N5", IsActive: true},
			}, nil
		},
		updateLevelStatus: func(_ context.Context, id uuid.UUID, isActive bool) (model.Level, error) {
			if id != levelID {
				t.Fatalf("unexpected level id: %v", id)
			}
			return model.Level{ID: id, Code: "N5", Name: "JLPT N5", IsActive: isActive}, nil
		},
	}

	svc := newStubService(repo)
	pubRes, err := svc.PublicLevels(ctx)
	if err != nil {
		t.Fatalf("PublicLevels() error = %v", err)
	}
	if !activeCalled || levelsCalled || len(pubRes.Data) != 1 || !pubRes.Data[0].IsActive {
		t.Fatalf("PublicLevels did not use ActiveLevels properly: activeCalled=%v levelsCalled=%v data=%+v", activeCalled, levelsCalled, pubRes.Data)
	}

	if _, err := svc.UpdateAdminLevelStatus(ctx, levelID, model.UpdateLevelStatusRequest{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for nil is_active, got %v", err)
	}

	isTrue := true
	toggled, err := svc.UpdateAdminLevelStatus(ctx, levelID, model.UpdateLevelStatusRequest{IsActive: &isTrue})
	if err != nil || !toggled.Data.IsActive {
		t.Fatalf("UpdateAdminLevelStatus failed: err=%v data=%+v", err, toggled)
	}
}
