package kanji

import (
	"context"
	"fmt"
	"strings"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Service interface {
	ListStudent(ctx context.Context, f Filter) ([]KanjiSummary, utils.PaginationMeta, error)
	GetStudentDetail(ctx context.Context, userID, id uuid.UUID) (KanjiDetail, error)
	ListSets(ctx context.Context, userID uuid.UUID, levelCode string) ([]KanjiSet, error)
	ResolveSet(ctx context.Context, setID uuid.UUID) (ResolvedSet, error)

	ListAdmin(ctx context.Context, f Filter) ([]AdminKanjiSummary, utils.PaginationMeta, error)
	GetAdminDetail(ctx context.Context, id uuid.UUID) (AdminKanjiDetail, error)
	UpdateAdmin(ctx context.Context, id uuid.UUID, in UpdateKanjiInput) (AdminKanjiDetail, error)
	ListRadicals(ctx context.Context) ([]Radical, error)
	UpdateRadical(ctx context.Context, id int16, in UpdateRadicalInput) (Radical, error)
}

type service struct {
	tx          db.WithTx
	repo        Repository
	levelAccess LevelAccessChecker
	clock       func() time.Time
}

func NewService(tx db.WithTx, repo Repository, levelAccess LevelAccessChecker) Service {
	if levelAccess == nil {
		levelAccess = AllowAllLevelAccess{}
	}
	return &service{
		tx:          tx,
		repo:        repo,
		levelAccess: levelAccess,
		clock:       time.Now,
	}
}

func (s *service) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

func (s *service) execTx(ctx context.Context, fn func(repo Repository) error) error {
	if s.tx != nil {
		return s.tx.Exec(ctx, func(tx pgx.Tx) error {
			return fn(s.repo.UseTx(tx))
		})
	}
	return fn(s.repo)
}

func (s *service) ListStudent(ctx context.Context, f Filter) ([]KanjiSummary, utils.PaginationMeta, error) {
	if err := f.Validate(false); err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	items, total, err := s.repo.ListStudentPaginated(ctx, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (s *service) GetStudentDetail(ctx context.Context, userID, id uuid.UUID) (KanjiDetail, error) {
	raw, err := s.repo.GetByID(ctx, id, false)
	if err != nil {
		return KanjiDetail{}, err
	}
	if raw.LevelID != nil {
		allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, *raw.LevelID)
		if err != nil {
			return KanjiDetail{}, err
		}
		if !allowed {
			return KanjiDetail{}, ErrLevelAccessRequired
		}
	}

	kotobaExamples, err := s.repo.ListKotobaExamples(ctx, raw.Character, raw.LevelID, MaxKotobaExamples)
	if err != nil {
		return KanjiDetail{}, err
	}
	manualExamples, err := s.repo.ListManualExamples(ctx, raw.ID)
	if err != nil {
		return KanjiDetail{}, err
	}

	return KanjiDetail{
		KanjiSummary: KanjiSummary{
			ID:            raw.ID,
			Character:     raw.Character,
			Level:         raw.Level,
			OrderIndex:    raw.OrderIndex,
			MeaningsID:    raw.MeaningsID,
			Onyomi:        raw.Onyomi,
			Kunyomi:       raw.Kunyomi,
			StrokeCount:   raw.StrokeCount,
			Radical:       raw.Radical,
			Frequency:     raw.Frequency,
			HasStrokeData: raw.HasStrokeData,
		},
		StrokeData:     raw.StrokeData,
		KotobaExamples: kotobaExamples,
		ManualExamples: manualExamples,
		CreatedAt:      raw.CreatedAt,
		UpdatedAt:      raw.UpdatedAt,
	}, nil
}

func chunkPublishedSets(rows []PublishedSetKanjiRow) ([]KanjiSet, []ResolvedSet) {
	type levelGroup struct {
		levelID   uuid.UUID
		levelCode string
		items     []PublishedSetKanjiRow
	}
	groups := make([]*levelGroup, 0, len(CanonicalJLPTLevels))
	byLevel := make(map[uuid.UUID]*levelGroup, len(CanonicalJLPTLevels))

	for _, r := range rows {
		g, ok := byLevel[r.LevelID]
		if !ok {
			g = &levelGroup{levelID: r.LevelID, levelCode: r.LevelCode}
			byLevel[r.LevelID] = g
			groups = append(groups, g)
		}
		g.items = append(g.items, r)
	}

	sets := make([]KanjiSet, 0)
	resolved := make([]ResolvedSet, 0)
	for _, g := range groups {
		for start := 0; start < len(g.items); start += SetSize {
			end := start + SetSize
			if end > len(g.items) {
				end = len(g.items)
			}
			chunk := g.items[start:end]
			setNumber := (start / SetSize) + 1
			setID := DeterministicSetID(g.levelID, setNumber)

			preview := make([]KanjiSetPreviewItem, 0, len(chunk))
			ids := make([]uuid.UUID, 0, len(chunk))
			for _, item := range chunk {
				preview = append(preview, KanjiSetPreviewItem{
					ID:         item.ID,
					Character:  item.Character,
					MeaningsID: nonNilSlice(item.MeaningsID),
				})
				ids = append(ids, item.ID)
			}

			sets = append(sets, KanjiSet{
				SetID:        setID,
				Level:        g.levelCode,
				SetNumber:    setNumber,
				Title:        fmt.Sprintf("Kanji %s — Set %d", g.levelCode, setNumber),
				KanjiCount:   len(chunk),
				KanjiPreview: preview,
			})
			resolved = append(resolved, ResolvedSet{
				SetID:     setID,
				LevelID:   g.levelID,
				LevelCode: g.levelCode,
				SetNumber: setNumber,
				KanjiIDs:  ids,
			})
		}
	}
	return sets, resolved
}

func (s *service) ListSets(ctx context.Context, userID uuid.UUID, levelCode string) ([]KanjiSet, error) {
	levelCode = strings.ToUpper(strings.TrimSpace(levelCode))
	if levelCode != "" && !validLevel(levelCode) {
		return nil, FieldErrors{"level": "Level harus salah satu dari N5, N4, N3, N2, atau N1."}
	}

	rows, err := s.repo.ListPublishedForSets(ctx, levelCode)
	if err != nil {
		return nil, err
	}
	allowedByLevel := make(map[uuid.UUID]bool)
	filteredRows := make([]PublishedSetKanjiRow, 0, len(rows))
	for _, r := range rows {
		allowed, checked := allowedByLevel[r.LevelID]
		if !checked {
			allowed, err = s.levelAccess.CanAccessLevel(ctx, userID, r.LevelID)
			if err != nil {
				return nil, err
			}
			allowedByLevel[r.LevelID] = allowed
		}
		if allowed {
			filteredRows = append(filteredRows, r)
		}
	}
	sets, _ := chunkPublishedSets(filteredRows)
	if len(sets) == 0 {
		return sets, nil
	}

	tz, err := s.repo.GetUserTimezone(ctx, userID)
	if err != nil {
		return nil, err
	}
	_, _, dayEndUTC := activity.LocalDay(s.now(), tz)

	setIDs := make([]uuid.UUID, len(sets))
	for i, st := range sets {
		setIDs[i] = st.SetID
	}
	statsBySet, err := s.repo.GetSetSRSStats(ctx, userID, setIDs, dayEndUTC)
	if err != nil {
		return nil, err
	}

	for i := range sets {
		if st, ok := statsBySet[sets[i].SetID]; ok {
			sets[i].Enrolled = st.Enrolled
			sets[i].EnrolledAt = st.EnrolledAt
			sets[i].TotalCards = st.TotalCards
			sets[i].NewCards = st.NewCards
			sets[i].LearningCards = st.LearningCards
			sets[i].ReviewCards = st.ReviewCards
			sets[i].MasteredCards = st.MasteredCards
			sets[i].DueCards = st.DueCards
		}
	}
	return sets, nil
}

func (s *service) ResolveSet(ctx context.Context, setID uuid.UUID) (ResolvedSet, error) {
	if setID == uuid.Nil {
		return ResolvedSet{}, ErrSetNotFound
	}
	rows, err := s.repo.ListPublishedForSets(ctx, "")
	if err != nil {
		return ResolvedSet{}, err
	}
	_, resolved := chunkPublishedSets(rows)
	for _, r := range resolved {
		if r.SetID == setID {
			return r, nil
		}
	}
	return ResolvedSet{}, ErrSetNotFound
}

func (s *service) ListAdmin(ctx context.Context, f Filter) ([]AdminKanjiSummary, utils.PaginationMeta, error) {
	if err := f.Validate(true); err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	items, total, err := s.repo.ListAdminPaginated(ctx, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (s *service) GetAdminDetail(ctx context.Context, id uuid.UUID) (AdminKanjiDetail, error) {
	detail, err := s.repo.GetByID(ctx, id, true)
	if err != nil {
		return AdminKanjiDetail{}, err
	}
	kotobaExamples, err := s.repo.ListKotobaExamples(ctx, detail.Character, detail.LevelID, MaxKotobaExamples)
	if err != nil {
		return AdminKanjiDetail{}, err
	}
	manualExamples, err := s.repo.ListManualExamples(ctx, detail.ID)
	if err != nil {
		return AdminKanjiDetail{}, err
	}
	detail.KotobaExamples = kotobaExamples
	detail.ManualExamples = manualExamples
	return detail, nil
}

func (s *service) UpdateAdmin(ctx context.Context, id uuid.UUID, in UpdateKanjiInput) (AdminKanjiDetail, error) {
	if err := in.Validate(); err != nil {
		return AdminKanjiDetail{}, err
	}

	var updated AdminKanjiDetail
	err := s.execTx(ctx, func(repo Repository) error {
		currentVersion, err := repo.LockKanjiVersion(ctx, id)
		if err != nil {
			return err
		}
		if currentVersion != in.Version {
			return ErrConflict
		}

		levelID, err := repo.ResolveLevelID(ctx, in.Level, in.LevelID)
		if err != nil {
			return err
		}
		if in.IsPublished && levelID == nil {
			return FieldErrors{"level": "Level JLPT wajib diisi sebelum mempublikasikan kanji."}
		}

		if err := repo.UpdateKanjiAndExamples(ctx, id, levelID, in); err != nil {
			return err
		}

		detail, err := repo.GetByID(ctx, id, true)
		if err != nil {
			return err
		}
		kotobaExamples, err := repo.ListKotobaExamples(ctx, detail.Character, detail.LevelID, MaxKotobaExamples)
		if err != nil {
			return err
		}
		manualExamples, err := repo.ListManualExamples(ctx, detail.ID)
		if err != nil {
			return err
		}
		detail.KotobaExamples = kotobaExamples
		detail.ManualExamples = manualExamples
		updated = detail
		return nil
	})
	if err != nil {
		return AdminKanjiDetail{}, err
	}
	return updated, nil
}

func (s *service) ListRadicals(ctx context.Context) ([]Radical, error) {
	return s.repo.ListRadicals(ctx)
}

func (s *service) UpdateRadical(ctx context.Context, id int16, in UpdateRadicalInput) (Radical, error) {
	if id < 1 || id > 214 {
		return Radical{}, FieldErrors{"id": "ID radikal harus antara 1 sampai 214."}
	}
	if err := in.Validate(); err != nil {
		return Radical{}, err
	}
	return s.repo.UpdateRadicalName(ctx, id, in.NameID)
}
