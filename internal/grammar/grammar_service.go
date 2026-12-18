package grammar

import (
	"context"
	"strings"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Service interface {
	// Student operations
	ListStudentTopics(ctx context.Context, userID uuid.UUID, f TopicFilter) ([]TopicSummary, error)
	GetStudentTopic(ctx context.Context, userID, topicID uuid.UUID) (TopicDetail, error)
	ListStudentPoints(ctx context.Context, f PointFilter) ([]PointSummary, utils.PaginationMeta, error)
	GetStudentPoint(ctx context.Context, userID, pointID uuid.UUID) (PointDetail, error)
	CheckStar(ctx context.Context, userID, pointID uuid.UUID, req StarCheckRequest) (StarCheckData, error)
	SetMistakeRecorder(r MistakeRecorder)
	ResolveTopicForSRS(ctx context.Context, topicID uuid.UUID) (ResolvedTopic, error)

	// Admin topic operations
	ListAdminTopics(ctx context.Context, f TopicFilter) ([]AdminTopic, utils.PaginationMeta, error)
	GetAdminTopic(ctx context.Context, id uuid.UUID) (AdminTopic, error)
	CreateTopic(ctx context.Context, in TopicInput) (AdminTopic, error)
	UpdateTopic(ctx context.Context, id uuid.UUID, in TopicInput) (AdminTopic, error)
	DeleteTopic(ctx context.Context, id uuid.UUID) error

	// Admin point operations
	ListAdminPoints(ctx context.Context, f PointFilter) ([]AdminPointSummary, utils.PaginationMeta, error)
	GetAdminPoint(ctx context.Context, id uuid.UUID) (AdminPointDetail, error)
	CreatePoint(ctx context.Context, in PointInput) (AdminPointDetail, error)
	UpdatePoint(ctx context.Context, id uuid.UUID, in PointInput) (AdminPointDetail, error)
	DeletePoint(ctx context.Context, id uuid.UUID) error
}

type service struct {
	tx              db.WithTx
	repo            Repository
	levelAccess     LevelAccessChecker
	mistakeRecorder MistakeRecorder
	clock           func() time.Time
}

func (s *service) SetMistakeRecorder(r MistakeRecorder) {
	s.mistakeRecorder = r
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

func (s *service) ListStudentTopics(ctx context.Context, userID uuid.UUID, f TopicFilter) ([]TopicSummary, error) {
	if err := f.Validate(false); err != nil {
		return nil, err
	}
	topics, err := s.repo.ListStudentTopics(ctx, f)
	if err != nil {
		return nil, err
	}
	allowedByLevel := make(map[uuid.UUID]bool)
	filtered := make([]TopicSummary, 0, len(topics))
	for _, t := range topics {
		if t.levelID == uuid.Nil {
			filtered = append(filtered, t)
			continue
		}
		allowed, checked := allowedByLevel[t.levelID]
		if !checked {
			allowed, err = s.levelAccess.CanAccessLevel(ctx, userID, t.levelID)
			if err != nil {
				return nil, err
			}
			allowedByLevel[t.levelID] = allowed
		}
		if allowed {
			filtered = append(filtered, t)
		}
	}
	topics = filtered
	if len(topics) == 0 {
		return topics, nil
	}

	tz, err := s.repo.GetUserTimezone(ctx, userID)
	if err != nil {
		return nil, err
	}
	_, _, dayEndUTC := activity.LocalDay(s.now(), tz)

	ids := make([]uuid.UUID, len(topics))
	for i, t := range topics {
		ids[i] = t.ID
	}
	statsByTopic, err := s.repo.ListTopicSRSStats(ctx, userID, ids, dayEndUTC)
	if err != nil {
		return nil, err
	}
	for i := range topics {
		if st, ok := statsByTopic[topics[i].ID]; ok {
			topics[i].Enrolled = st.Enrolled
			topics[i].EnrolledAt = st.EnrolledAt
			topics[i].TotalCards = st.TotalCards
			topics[i].NewCards = st.NewCards
			topics[i].LearningCards = st.LearningCards
			topics[i].ReviewCards = st.ReviewCards
			topics[i].MasteredCards = st.MasteredCards
			topics[i].DueCards = st.DueCards
		}
	}
	return topics, nil
}

func (s *service) GetStudentTopic(ctx context.Context, userID, topicID uuid.UUID) (TopicDetail, error) {
	detail, levelID, err := s.repo.GetStudentTopic(ctx, topicID)
	if err != nil {
		return TopicDetail{}, err
	}
	allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, levelID)
	if err != nil {
		return TopicDetail{}, err
	}
	if !allowed {
		return TopicDetail{}, ErrLevelAccessRequired
	}

	tz, err := s.repo.GetUserTimezone(ctx, userID)
	if err != nil {
		return TopicDetail{}, err
	}
	_, _, dayEndUTC := activity.LocalDay(s.now(), tz)
	statsByTopic, err := s.repo.ListTopicSRSStats(ctx, userID, []uuid.UUID{topicID}, dayEndUTC)
	if err != nil {
		return TopicDetail{}, err
	}
	if st, ok := statsByTopic[topicID]; ok {
		detail.Enrolled = st.Enrolled
		detail.EnrolledAt = st.EnrolledAt
		detail.TotalCards = st.TotalCards
		detail.NewCards = st.NewCards
		detail.LearningCards = st.LearningCards
		detail.ReviewCards = st.ReviewCards
		detail.MasteredCards = st.MasteredCards
		detail.DueCards = st.DueCards
	}
	return detail, nil
}

func (s *service) ListStudentPoints(ctx context.Context, f PointFilter) ([]PointSummary, utils.PaginationMeta, error) {
	if err := f.Validate(false); err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	items, total, err := s.repo.ListStudentPointsPaginated(ctx, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (s *service) GetStudentPoint(ctx context.Context, userID, pointID uuid.UUID) (PointDetail, error) {
	detail, levelID, relatedIDs, err := s.repo.GetStudentPoint(ctx, pointID)
	if err != nil {
		return PointDetail{}, err
	}
	allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, levelID)
	if err != nil {
		return PointDetail{}, err
	}
	if !allowed {
		return PointDetail{}, ErrLevelAccessRequired
	}

	examples, err := s.repo.ListExamplesByPointID(ctx, pointID)
	if err != nil {
		return PointDetail{}, err
	}
	related, err := s.repo.ListRelatedPoints(ctx, relatedIDs, true)
	if err != nil {
		return PointDetail{}, err
	}
	detail.Examples = examples
	detail.RelatedPoints = related
	return detail, nil
}

func (s *service) CheckStar(ctx context.Context, userID, pointID uuid.UUID, req StarCheckRequest) (StarCheckData, error) {
	if req.ExampleID == uuid.Nil {
		return StarCheckData{}, FieldErrors{"example_id": "example_id wajib diisi."}
	}
	if len(req.PlacedTokens) != 4 {
		return StarCheckData{}, FieldErrors{"placed_tokens": "placed_tokens harus berisi tepat 4 token."}
	}
	detail, err := s.GetStudentPoint(ctx, userID, pointID)
	if err != nil {
		return StarCheckData{}, err
	}
	var target *GrammarExample
	for i := range detail.Examples {
		if detail.Examples[i].ID == req.ExampleID {
			target = &detail.Examples[i]
			break
		}
	}
	if target == nil {
		return StarCheckData{}, ErrPointNotFound
	}
	win, ok := ComputeStarWindow(target.Tokens, target.HighlightText)
	if !ok {
		return StarCheckData{}, FieldErrors{"example_id": "Contoh kalimat ini tidak memiliki cukup token untuk latihan ★."}
	}

	isCorrect := true
	for i := 0; i < 4; i++ {
		if strings.TrimSpace(req.PlacedTokens[i]) != strings.TrimSpace(win.ExpectedTokens[i]) {
			isCorrect = false
			break
		}
	}

	if s.mistakeRecorder != nil {
		_ = s.mistakeRecorder.RecordGrammarStarAnswer(ctx, userID, pointID, target.ID, detail.Level, isCorrect)
	}

	return StarCheckData{
		GrammarPointID:    pointID,
		ExampleID:         target.ID,
		IsCorrect:         isCorrect,
		ExpectedTokens:    win.ExpectedTokens,
		StarPosition:      win.StarPosition,
		ExpectedStarToken: win.ExpectedTokens[win.StarPosition],
		Japanese:          target.Japanese,
		Indonesian:        target.Indonesian,
	}, nil
}

func (s *service) ResolveTopicForSRS(ctx context.Context, topicID uuid.UUID) (ResolvedTopic, error) {
	if topicID == uuid.Nil {
		return ResolvedTopic{}, ErrTopicNotFound
	}
	return s.repo.ResolvePublishedTopicForSRS(ctx, topicID)
}

func (s *service) ListAdminTopics(ctx context.Context, f TopicFilter) ([]AdminTopic, utils.PaginationMeta, error) {
	if err := f.Validate(true); err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	items, total, err := s.repo.ListAdminTopicsPaginated(ctx, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (s *service) GetAdminTopic(ctx context.Context, id uuid.UUID) (AdminTopic, error) {
	return s.repo.GetAdminTopic(ctx, id)
}

func (s *service) CreateTopic(ctx context.Context, in TopicInput) (AdminTopic, error) {
	if err := in.Validate(false); err != nil {
		return AdminTopic{}, err
	}
	var created AdminTopic
	err := s.execTx(ctx, func(repo Repository) error {
		levelID, err := repo.ResolveLevelID(ctx, in.Level, in.LevelID)
		if err != nil {
			return err
		}
		id := uuid.New()
		if err := repo.CreateTopic(ctx, id, levelID, in); err != nil {
			return err
		}
		created, err = repo.GetAdminTopic(ctx, id)
		return err
	})
	return created, err
}

func (s *service) UpdateTopic(ctx context.Context, id uuid.UUID, in TopicInput) (AdminTopic, error) {
	if err := in.Validate(true); err != nil {
		return AdminTopic{}, err
	}
	var updated AdminTopic
	err := s.execTx(ctx, func(repo Repository) error {
		currentVersion, err := repo.LockTopicVersion(ctx, id)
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
		if err := repo.UpdateTopic(ctx, id, levelID, in); err != nil {
			return err
		}
		updated, err = repo.GetAdminTopic(ctx, id)
		return err
	})
	return updated, err
}

func (s *service) DeleteTopic(ctx context.Context, id uuid.UUID) error {
	return s.execTx(ctx, func(repo Repository) error {
		return repo.DeleteTopic(ctx, id)
	})
}

func (s *service) ListAdminPoints(ctx context.Context, f PointFilter) ([]AdminPointSummary, utils.PaginationMeta, error) {
	if err := f.Validate(true); err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	items, total, err := s.repo.ListAdminPointsPaginated(ctx, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (s *service) hydrateAdminPoint(ctx context.Context, repo Repository, id uuid.UUID) (AdminPointDetail, error) {
	detail, err := repo.GetAdminPoint(ctx, id)
	if err != nil {
		return AdminPointDetail{}, err
	}
	examples, err := repo.ListExamplesByPointID(ctx, id)
	if err != nil {
		return AdminPointDetail{}, err
	}
	related, err := repo.ListRelatedPoints(ctx, detail.RelatedPointIDs, false)
	if err != nil {
		return AdminPointDetail{}, err
	}
	detail.Examples = examples
	detail.ExampleCount = len(examples)
	detail.RelatedPoints = related
	return detail, nil
}

func (s *service) GetAdminPoint(ctx context.Context, id uuid.UUID) (AdminPointDetail, error) {
	return s.hydrateAdminPoint(ctx, s.repo, id)
}

func (s *service) resolvePointLevelAndRelated(ctx context.Context, repo Repository, in PointInput) (uuid.UUID, error) {
	topicLevelID, err := repo.GetTopicLevelID(ctx, in.TopicID)
	if err != nil {
		return uuid.Nil, err
	}
	levelID := topicLevelID
	if in.Level != "" || in.LevelID != nil {
		levelID, err = repo.ResolveLevelID(ctx, in.Level, in.LevelID)
		if err != nil {
			return uuid.Nil, err
		}
	}
	if len(in.RelatedPointIDs) > 0 {
		existingCount, err := repo.CountExistingPoints(ctx, in.RelatedPointIDs)
		if err != nil {
			return uuid.Nil, err
		}
		if existingCount != len(in.RelatedPointIDs) {
			return uuid.Nil, FieldErrors{"related_point_ids": "Satu atau lebih pola terkait tidak ditemukan."}
		}
	}
	return levelID, nil
}

func (s *service) CreatePoint(ctx context.Context, in PointInput) (AdminPointDetail, error) {
	if err := in.Validate(false, uuid.Nil); err != nil {
		return AdminPointDetail{}, err
	}
	var created AdminPointDetail
	err := s.execTx(ctx, func(repo Repository) error {
		levelID, err := s.resolvePointLevelAndRelated(ctx, repo, in)
		if err != nil {
			return err
		}
		id := uuid.New()
		if err := repo.CreatePointAndExamples(ctx, id, levelID, in); err != nil {
			return err
		}
		created, err = s.hydrateAdminPoint(ctx, repo, id)
		return err
	})
	return created, err
}

func (s *service) UpdatePoint(ctx context.Context, id uuid.UUID, in PointInput) (AdminPointDetail, error) {
	if err := in.Validate(true, id); err != nil {
		return AdminPointDetail{}, err
	}
	var updated AdminPointDetail
	err := s.execTx(ctx, func(repo Repository) error {
		currentVersion, err := repo.LockPointVersion(ctx, id)
		if err != nil {
			return err
		}
		if currentVersion != in.Version {
			return ErrConflict
		}
		levelID, err := s.resolvePointLevelAndRelated(ctx, repo, in)
		if err != nil {
			return err
		}
		if err := repo.UpdatePointAndExamples(ctx, id, levelID, in); err != nil {
			return err
		}
		updated, err = s.hydrateAdminPoint(ctx, repo, id)
		return err
	})
	return updated, err
}

func (s *service) DeletePoint(ctx context.Context, id uuid.UUID) error {
	return s.execTx(ctx, func(repo Repository) error {
		return repo.DeletePoint(ctx, id)
	})
}
