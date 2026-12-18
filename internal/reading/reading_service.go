package reading

import (
	"context"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/jatokenizer"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Service interface {
	// Student operations
	ListStudent(ctx context.Context, userID uuid.UUID, f Filter) ([]ReadingSummary, utils.PaginationMeta, error)
	GetStudentDetail(ctx context.Context, userID, id uuid.UUID) (ReadingDetail, error)
	CheckAnswers(ctx context.Context, userID, readingID uuid.UUID, req CheckAnswersRequest) (CheckAnswersData, error)
	SetMistakeRecorder(r MistakeRecorder)

	// Admin operations
	Preview(ctx context.Context, in PreviewInput) (PreviewData, error)
	ListAdmin(ctx context.Context, f Filter) ([]AdminReadingSummary, utils.PaginationMeta, error)
	GetAdminDetail(ctx context.Context, id uuid.UUID) (AdminReadingDetail, error)
	Create(ctx context.Context, in ReadingInput) (AdminReadingDetail, error)
	Update(ctx context.Context, id uuid.UUID, in ReadingInput) (AdminReadingDetail, error)
	Delete(ctx context.Context, id uuid.UUID) error
}

type service struct {
	tx              db.WithTx
	repo            Repository
	tokenizer       jatokenizer.Tokenizer
	levelAccess     LevelAccessChecker
	mistakeRecorder MistakeRecorder
	clock           func() time.Time
}

func (s *service) SetMistakeRecorder(r MistakeRecorder) {
	s.mistakeRecorder = r
}

func NewService(tx db.WithTx, repo Repository, tokenizer jatokenizer.Tokenizer, levelAccess LevelAccessChecker) Service {
	if levelAccess == nil {
		levelAccess = AllowAllLevelAccess{}
	}
	return &service{
		tx:          tx,
		repo:        repo,
		tokenizer:   tokenizer,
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

func (s *service) ListStudent(ctx context.Context, userID uuid.UUID, f Filter) ([]ReadingSummary, utils.PaginationMeta, error) {
	if err := f.Validate(false); err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	tz, err := s.repo.GetUserTimezone(ctx, userID)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	localDay, _, _ := activity.LocalDay(s.now(), tz)

	items, total, err := s.repo.ListStudentPaginated(ctx, userID, localDay, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	// Gate by LevelAccessChecker per distinct level_id
	allowedByLevel := make(map[uuid.UUID]bool)
	filtered := make([]ReadingSummary, 0, len(items))
	for _, item := range items {
		if item.levelID == uuid.Nil {
			filtered = append(filtered, item)
			continue
		}
		allowed, checked := allowedByLevel[item.levelID]
		if !checked {
			allowed, err = s.levelAccess.CanAccessLevel(ctx, userID, item.levelID)
			if err != nil {
				return nil, utils.PaginationMeta{}, err
			}
			allowedByLevel[item.levelID] = allowed
		}
		if allowed {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) != len(items) && !f.Pagination.Paginated {
		total = len(filtered)
	}
	return filtered, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (s *service) GetStudentDetail(ctx context.Context, userID, id uuid.UUID) (ReadingDetail, error) {
	tz, err := s.repo.GetUserTimezone(ctx, userID)
	if err != nil {
		return ReadingDetail{}, err
	}
	localDay, _, _ := activity.LocalDay(s.now(), tz)

	detail, levelID, err := s.repo.GetStudentDetail(ctx, userID, localDay, id)
	if err != nil {
		return ReadingDetail{}, err
	}
	allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, levelID)
	if err != nil {
		return ReadingDetail{}, err
	}
	if !allowed {
		return ReadingDetail{}, ErrLevelAccessRequired
	}

	questions, err := s.repo.ListQuestionsByReadingID(ctx, id)
	if err != nil {
		return ReadingDetail{}, err
	}
	detail.Questions = questions
	return detail, nil
}

func (s *service) CheckAnswers(ctx context.Context, userID, readingID uuid.UUID, req CheckAnswersRequest) (CheckAnswersData, error) {
	if len(req.Answers) == 0 {
		return CheckAnswersData{}, FieldErrors{"answers": "Kirim minimal satu jawaban."}
	}
	detail, err := s.GetStudentDetail(ctx, userID, readingID)
	if err != nil {
		return CheckAnswersData{}, err
	}
	history, storesHistory := s.repo.(interface {
		recordReadingHistory(context.Context, activity.HistoryCompletion) (bool, error)
		previousReadingResult(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (CheckAnswersData, bool, error)
	})
	captureHistory := storesHistory && req.CompletionID != nil
	if captureHistory {
		saved, found, err := history.previousReadingResult(ctx, userID, readingID, *req.CompletionID)
		if found || err != nil {
			return saved, err
		}
	}
	qMap := make(map[uuid.UUID]ReadingQuestion, len(detail.Questions))
	for _, q := range detail.Questions {
		qMap[q.ID] = q
	}

	results := make([]CheckAnswerResult, 0, len(req.Answers))
	seen := make(map[uuid.UUID]bool, len(req.Answers))
	if req.CompletionID != nil && (*req.CompletionID == uuid.Nil || len(req.Answers) != len(detail.Questions)) {
		return CheckAnswersData{}, FieldErrors{"answers": "Jawab seluruh soal untuk menyelesaikan kuis."}
	}
	correctCount := 0
	for _, ans := range req.Answers {
		q, ok := qMap[ans.QuestionID]
		if !ok {
			return CheckAnswersData{}, FieldErrors{"answers": "Soal tidak ditemukan pada bacaan ini."}
		}
		if req.CompletionID != nil && seen[ans.QuestionID] {
			return CheckAnswersData{}, FieldErrors{"answers": "Kirim satu jawaban per soal."}
		}
		seen[ans.QuestionID] = true
		if int(ans.SelectedIndex) < 0 || int(ans.SelectedIndex) >= len(q.Options) {
			return CheckAnswersData{}, FieldErrors{"answers": "selected_index di luar jangkauan pilihan."}
		}
		isCorrect := ans.SelectedIndex == q.CorrectIndex
		if isCorrect {
			correctCount++
		}
		results = append(results, CheckAnswerResult{
			QuestionID:    q.ID,
			SelectedIndex: ans.SelectedIndex,
			IsCorrect:     isCorrect,
			CorrectIndex:  q.CorrectIndex,
			Explanation:   q.Explanation,
		})
	}
	result := CheckAnswersData{ReadingID: readingID, Total: len(results), CorrectCount: correctCount, Results: results}
	if captureHistory {
		inserted, err := history.recordReadingHistory(ctx, activity.HistoryCompletion{
			UserID: userID, RecordID: *req.CompletionID, Origin: "reading_quiz", Kind: "reading_completed",
			SourceID: &readingID, Title: detail.Title, Level: detail.Level, OccurredAt: s.now(), Receipt: result,
			Metadata: map[string]any{"completion_type": "quiz", "correct_count": correctCount, "total_items": len(results)},
		})
		if err != nil {
			return CheckAnswersData{}, err
		}
		if !inserted {
			saved, found, err := history.previousReadingResult(ctx, userID, readingID, *req.CompletionID)
			if err == nil && !found {
				err = FieldErrors{"completion_id": "completion_id sudah digunakan."}
			}
			return saved, err
		}
	}
	if s.mistakeRecorder != nil {
		for _, result := range results {
			_ = s.mistakeRecorder.RecordReadingAnswer(ctx, userID, result.QuestionID, detail.Level, result.IsCorrect)
		}
	}
	return result, nil
}

func (s *service) Preview(ctx context.Context, in PreviewInput) (PreviewData, error) {
	if err := in.Validate(); err != nil {
		return PreviewData{}, err
	}
	stored, err := BuildAnnotation(ctx, s.tokenizer, in.BodyRaw, in.TokenOverrides, s.repo.LookupGlosses)
	if err != nil {
		return PreviewData{}, err
	}
	return PreviewData{
		Annotation:     Annotation{Paragraphs: stored.Paragraphs},
		TokenOverrides: stored.Overrides,
		CharCount:      CountNonSpaceRunes(in.BodyRaw),
		ParagraphCount: len(stored.Paragraphs),
	}, nil
}

func (s *service) ListAdmin(ctx context.Context, f Filter) ([]AdminReadingSummary, utils.PaginationMeta, error) {
	if err := f.Validate(true); err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	items, total, err := s.repo.ListAdminPaginated(ctx, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (s *service) hydrateAdminDetail(ctx context.Context, repo Repository, id uuid.UUID) (AdminReadingDetail, error) {
	detail, err := repo.GetAdminDetail(ctx, id)
	if err != nil {
		return AdminReadingDetail{}, err
	}
	questions, err := repo.ListQuestionsByReadingID(ctx, id)
	if err != nil {
		return AdminReadingDetail{}, err
	}
	detail.Questions = questions
	detail.QuestionCount = len(questions)
	return detail, nil
}

func (s *service) GetAdminDetail(ctx context.Context, id uuid.UUID) (AdminReadingDetail, error) {
	return s.hydrateAdminDetail(ctx, s.repo, id)
}

func (s *service) Create(ctx context.Context, in ReadingInput) (AdminReadingDetail, error) {
	if err := in.Validate(false); err != nil {
		return AdminReadingDetail{}, err
	}

	var created AdminReadingDetail
	err := s.execTx(ctx, func(repo Repository) error {
		levelID, err := repo.ResolveLevelID(ctx, in.Level, in.LevelID)
		if err != nil {
			return err
		}
		stored, err := BuildAnnotation(ctx, s.tokenizer, in.BodyRaw, in.TokenOverrides, repo.LookupGlosses)
		if err != nil {
			return err
		}
		id := uuid.New()
		if err := repo.CreateReadingAndQuestions(ctx, id, levelID, in, stored); err != nil {
			return err
		}
		created, err = s.hydrateAdminDetail(ctx, repo, id)
		return err
	})
	return created, err
}

func (s *service) Update(ctx context.Context, id uuid.UUID, in ReadingInput) (AdminReadingDetail, error) {
	if err := in.Validate(true); err != nil {
		return AdminReadingDetail{}, err
	}

	var updated AdminReadingDetail
	err := s.execTx(ctx, func(repo Repository) error {
		currentVersion, existingBodyRaw, existingOverrides, err := repo.LockReadingForUpdate(ctx, id)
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

		// Preserve existing admin token overrides when body_raw is unchanged and token_overrides was omitted.
		activeOverrides := in.TokenOverrides
		if activeOverrides == nil && in.BodyRaw == existingBodyRaw {
			activeOverrides = existingOverrides
		}
		stored, err := BuildAnnotation(ctx, s.tokenizer, in.BodyRaw, activeOverrides, repo.LookupGlosses)
		if err != nil {
			return err
		}
		if err := repo.UpdateReadingAndQuestions(ctx, id, levelID, in, stored); err != nil {
			return err
		}
		updated, err = s.hydrateAdminDetail(ctx, repo, id)
		return err
	})
	return updated, err
}

func (s *service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.execTx(ctx, func(repo Repository) error {
		return repo.DeleteReading(ctx, id)
	})
}
