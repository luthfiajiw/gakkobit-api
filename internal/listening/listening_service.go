package listening

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/supabasestorage"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Service interface {
	// Student operations
	ListStudentSets(ctx context.Context, userID uuid.UUID, f SetFilter) ([]StudentSetSummary, utils.PaginationMeta, error)
	GetStudentSetOverview(ctx context.Context, userID, setID uuid.UUID) (StudentSetOverview, error)
	StartAttempt(ctx context.Context, userID, setID uuid.UUID, req StartAttemptRequest) (AttemptStartData, error)
	AnswerPracticeItem(ctx context.Context, userID, attemptID uuid.UUID, req AnswerItemRequest) (PracticeAnswerData, error)
	SubmitAttempt(ctx context.Context, userID, attemptID uuid.UUID, req SubmitAttemptRequest) (SubmitAttemptData, error)
	GetAttemptDetail(ctx context.Context, userID, attemptID uuid.UUID) (AttemptDetailData, error)

	// Admin operations
	ListVoices() []VoiceInfo
	UploadImage(ctx context.Context, userID uuid.UUID, filename, contentType string, source io.Reader) (Media, error)
	ListAdminSets(ctx context.Context, f SetFilter) ([]AdminSetSummary, utils.PaginationMeta, error)
	GetAdminSetDetail(ctx context.Context, setID uuid.UUID) (AdminSetDetail, error)
	CreateSet(ctx context.Context, userID uuid.UUID, in SetInput) (AdminSetDetail, error)
	UpdateSet(ctx context.Context, userID, setID uuid.UUID, in SetInput) (AdminSetDetail, error)
	DeleteSet(ctx context.Context, setID uuid.UUID) error
	RenderSetAudio(ctx context.Context, userID, setID uuid.UUID) (RenderAudioData, error)
	SetMistakeRecorder(r MistakeRecorder)
}

type service struct {
	tx              db.WithTx
	repo            Repository
	activity        activity.Recorder
	levelAccess     LevelAccessChecker
	mistakeRecorder MistakeRecorder
	tts             TTSRenderer
	storage         MediaStorage
	audioBucket     string
	imageBucket     string
	clock           func() time.Time
}

func (s *service) SetMistakeRecorder(r MistakeRecorder) {
	s.mistakeRecorder = r
}

func NewService(
	tx db.WithTx,
	repo Repository,
	activityRecorder activity.Recorder,
	levelAccess LevelAccessChecker,
	tts TTSRenderer,
	storage MediaStorage,
	audioBucket string,
	imageBucket string,
) Service {
	if levelAccess == nil {
		levelAccess = AllowAllLevelAccess{}
	}
	if audioBucket == "" {
		audioBucket = "choukai-audio"
	}
	if imageBucket == "" {
		imageBucket = "choukai-images"
	}
	return &service{
		tx:          tx,
		repo:        repo,
		activity:    activityRecorder,
		levelAccess: levelAccess,
		tts:         tts,
		storage:     storage,
		audioBucket: audioBucket,
		imageBucket: imageBucket,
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

func (s *service) mediaURL(refs map[uuid.UUID]MediaRef, id *uuid.UUID) string {
	if id == nil || s.storage == nil {
		return ""
	}
	ref, ok := refs[*id]
	if !ok {
		return ""
	}
	return s.storage.PublicURL(ref.Bucket, ref.ObjectPath)
}

func collectMediaIDs(items []StoredItem) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{})
	ids := make([]uuid.UUID, 0)
	add := func(id *uuid.UUID) {
		if id == nil || *id == uuid.Nil {
			return
		}
		if _, ok := seen[*id]; ok {
			return
		}
		seen[*id] = struct{}{}
		ids = append(ids, *id)
	}
	for _, it := range items {
		add(it.AudioMediaID)
		add(it.SituationImageMediaID)
		for _, opt := range it.Options {
			add(opt.ImageMediaID)
			add(opt.AudioMediaID)
		}
	}
	return ids
}

func (s *service) buildStudentOptions(opts []StoredOption, refs map[uuid.UUID]MediaRef) []StudentOption {
	out := make([]StudentOption, 0, len(opts))
	for _, o := range opts {
		out = append(out, StudentOption{
			Index:    o.Index,
			Label:    o.Label,
			ImageURL: s.mediaURL(refs, o.ImageMediaID),
			AudioURL: s.mediaURL(refs, o.AudioMediaID),
		})
	}
	return out
}

func (s *service) buildAdminItems(items []StoredItem, refs map[uuid.UUID]MediaRef) []AdminItem {
	out := make([]AdminItem, 0, len(items))
	for _, it := range items {
		opts := make([]AdminOption, 0, len(it.Options))
		for _, o := range it.Options {
			opts = append(opts, AdminOption{
				StoredOption: o,
				ImageURL:     s.mediaURL(refs, o.ImageMediaID),
				AudioURL:     s.mediaURL(refs, o.AudioMediaID),
			})
		}
		out = append(out, AdminItem{
			ID:                    it.ID,
			ItemType:              it.ItemType,
			OrderIndex:            it.OrderIndex,
			PromptText:            it.PromptText,
			QuestionPosition:      it.QuestionPosition,
			Script:                it.Script,
			ScriptHash:            it.ScriptHash,
			AudioMediaID:          it.AudioMediaID,
			AudioURL:              s.mediaURL(refs, it.AudioMediaID),
			SituationImageMediaID: it.SituationImageMediaID,
			SituationImageURL:     s.mediaURL(refs, it.SituationImageMediaID),
			Options:               opts,
			CorrectIndex:          it.CorrectIndex,
			ExplanationHTML:       it.ExplanationHTML,
			CreatedAt:             it.CreatedAt,
			UpdatedAt:             it.UpdatedAt,
		})
	}
	return out
}

func (s *service) ListStudentSets(ctx context.Context, userID uuid.UUID, f SetFilter) ([]StudentSetSummary, utils.PaginationMeta, error) {
	if err := f.Validate(false); err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	tz, err := s.repo.GetUserTimezone(ctx, userID)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	localDay, _, _ := activity.LocalDay(s.now(), tz)

	items, total, err := s.repo.ListStudentSetsPaginated(ctx, userID, localDay, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}

	allowedByLevel := make(map[uuid.UUID]bool)
	filtered := make([]StudentSetSummary, 0, len(items))
	for _, it := range items {
		if it.levelID == uuid.Nil {
			filtered = append(filtered, it)
			continue
		}
		allowed, checked := allowedByLevel[it.levelID]
		if !checked {
			allowed, err = s.levelAccess.CanAccessLevel(ctx, userID, it.levelID)
			if err != nil {
				return nil, utils.PaginationMeta{}, err
			}
			allowedByLevel[it.levelID] = allowed
		}
		if allowed {
			filtered = append(filtered, it)
		}
	}
	if len(filtered) != len(items) && !f.Pagination.Paginated {
		total = len(filtered)
	}
	return filtered, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (s *service) GetStudentSetOverview(ctx context.Context, userID, setID uuid.UUID) (StudentSetOverview, error) {
	tz, err := s.repo.GetUserTimezone(ctx, userID)
	if err != nil {
		return StudentSetOverview{}, err
	}
	localDay, _, _ := activity.LocalDay(s.now(), tz)

	ov, levelID, err := s.repo.GetStudentSetOverview(ctx, userID, localDay, setID)
	if err != nil {
		return StudentSetOverview{}, err
	}
	allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, levelID)
	if err != nil {
		return StudentSetOverview{}, err
	}
	if !allowed {
		return StudentSetOverview{}, ErrLevelAccessRequired
	}
	return ov, nil
}

func (s *service) StartAttempt(ctx context.Context, userID, setID uuid.UUID, req StartAttemptRequest) (AttemptStartData, error) {
	if !req.Mode.Valid() {
		return AttemptStartData{}, FieldErrors{"mode": "mode harus practice atau simulation."}
	}
	tz, err := s.repo.GetUserTimezone(ctx, userID)
	if err != nil {
		return AttemptStartData{}, err
	}
	localDay, _, _ := activity.LocalDay(s.now(), tz)

	ov, levelID, err := s.repo.GetStudentSetOverview(ctx, userID, localDay, setID)
	if err != nil {
		return AttemptStartData{}, err
	}
	allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, levelID)
	if err != nil {
		return AttemptStartData{}, err
	}
	if !allowed {
		return AttemptStartData{}, ErrLevelAccessRequired
	}

	items, err := s.repo.ListItemsBySetID(ctx, setID)
	if err != nil {
		return AttemptStartData{}, err
	}
	mediaRefs, err := s.repo.GetMediaMap(ctx, collectMediaIDs(items))
	if err != nil {
		return AttemptStartData{}, err
	}

	attemptID := uuid.New()
	startedAt := s.now()
	if err := s.repo.CreateAttempt(ctx, attemptID, userID, setID, req.Mode, len(items), startedAt); err != nil {
		return AttemptStartData{}, err
	}

	studentItems := make([]StudentAttemptItem, 0, len(items))
	for _, it := range items {
		studentItems = append(studentItems, StudentAttemptItem{
			ID:                it.ID,
			ItemType:          it.ItemType,
			OrderIndex:        it.OrderIndex,
			PromptText:        it.PromptText,
			QuestionPosition:  it.QuestionPosition,
			AudioURL:          s.mediaURL(mediaRefs, it.AudioMediaID),
			SituationImageURL: s.mediaURL(mediaRefs, it.SituationImageMediaID),
			Options:           s.buildStudentOptions(it.Options, mediaRefs),
		})
	}

	return AttemptStartData{
		AttemptID: attemptID,
		SetID:     setID,
		Title:     ov.Title,
		Level:     ov.Level,
		ItemType:  ov.ItemType,
		Mode:      req.Mode,
		StartedAt: startedAt,
		Items:     studentItems,
	}, nil
}

func (s *service) AnswerPracticeItem(ctx context.Context, userID, attemptID uuid.UUID, req AnswerItemRequest) (PracticeAnswerData, error) {
	if req.ItemID == uuid.Nil {
		return PracticeAnswerData{}, FieldErrors{"item_id": "item_id wajib diisi."}
	}
	if req.SelectedIndex < 0 {
		return PracticeAnswerData{}, FieldErrors{"selected_index": "selected_index tidak valid."}
	}

	var out PracticeAnswerData
	err := s.execTx(ctx, func(repo Repository) error {
		att, err := repo.LockAttemptForUpdate(ctx, attemptID, userID)
		if err != nil {
			return err
		}
		if att.LevelID != uuid.Nil {
			allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, att.LevelID)
			if err != nil {
				return err
			}
			if !allowed {
				return ErrLevelAccessRequired
			}
		}
		if att.SubmittedAt != nil {
			return ErrAttemptAlreadySubmitted
		}
		if att.Mode != AttemptModePractice {
			return ErrPracticeModeOnly
		}

		items, err := repo.ListItemsBySetID(ctx, att.SetID)
		if err != nil {
			return err
		}
		var target *StoredItem
		for i := range items {
			if items[i].ID == req.ItemID {
				target = &items[i]
				break
			}
		}
		if target == nil {
			return ErrItemNotFound
		}
		if int(req.SelectedIndex) >= len(target.Options) {
			return FieldErrors{"selected_index": "selected_index di luar jumlah pilihan."}
		}

		isCorrect := req.SelectedIndex == target.CorrectIndex
		if err := repo.UpsertAnswer(ctx, attemptID, target.ID, req.SelectedIndex, isCorrect); err != nil {
			return err
		}
		out = PracticeAnswerData{
			ItemID:          target.ID,
			SelectedIndex:   req.SelectedIndex,
			IsCorrect:       isCorrect,
			CorrectIndex:    target.CorrectIndex,
			Script:          target.Script,
			ExplanationHTML: target.ExplanationHTML,
		}
		if s.mistakeRecorder != nil {
			_ = s.mistakeRecorder.RecordListeningAnswer(ctx, userID, target.ID, att.SetLevel, target.ItemType, isCorrect)
		}
		return nil
	})
	return out, err
}

func (s *service) SubmitAttempt(ctx context.Context, userID, attemptID uuid.UUID, req SubmitAttemptRequest) (SubmitAttemptData, error) {
	now := s.now()
	var (
		attRow       AttemptRow
		items        []StoredItem
		mediaRefs    map[uuid.UUID]MediaRef
		finalAnswers map[uuid.UUID]AnswerRow
		correctCount int
		scorePercent float64
	)

	err := s.execTx(ctx, func(repo Repository) error {
		att, err := repo.LockAttemptForUpdate(ctx, attemptID, userID)
		if err != nil {
			return err
		}
		if att.LevelID != uuid.Nil {
			allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, att.LevelID)
			if err != nil {
				return err
			}
			if !allowed {
				return ErrLevelAccessRequired
			}
		}
		if att.SubmittedAt != nil {
			return ErrAttemptAlreadySubmitted
		}
		attRow = att

		loadedItems, err := repo.ListItemsBySetID(ctx, att.SetID)
		if err != nil {
			return err
		}
		items = loadedItems

		itemByID := make(map[uuid.UUID]StoredItem, len(items))
		for _, it := range items {
			itemByID[it.ID] = it
		}

		// Load any prior answers saved during practice mode
		existingRows, err := repo.ListAnswersByAttemptID(ctx, attemptID)
		if err != nil {
			return err
		}
		merged := make(map[uuid.UUID]AnswerRow, len(items))
		for _, er := range existingRows {
			merged[er.ItemID] = er
		}

		// Merge newly submitted answers
		for i, ans := range req.Answers {
			prefix := fmt.Sprintf("answers.%d.", i)
			it, ok := itemByID[ans.ItemID]
			if !ok {
				return FieldErrors{prefix + "item_id": "Soal tidak termasuk dalam set choukai ini."}
			}
			if ans.SelectedIndex < 0 || int(ans.SelectedIndex) >= len(it.Options) {
				return FieldErrors{prefix + "selected_index": "selected_index di luar jumlah pilihan."}
			}
			isCorrect := ans.SelectedIndex == it.CorrectIndex
			if err := repo.UpsertAnswer(ctx, attemptID, it.ID, ans.SelectedIndex, isCorrect); err != nil {
				return err
			}
			merged[it.ID] = AnswerRow{
				ItemID:        it.ID,
				SelectedIndex: ans.SelectedIndex,
				IsCorrect:     isCorrect,
			}
		}

		correct := 0
		for _, it := range items {
			if ans, ok := merged[it.ID]; ok && ans.IsCorrect {
				correct++
			}
		}
		correctCount = correct
		if len(items) > 0 {
			scorePercent = math.Round(float64(correct)*10000.0/float64(len(items))) / 100.0
		}

		if err := repo.FinalizeAttempt(ctx, attemptID, correctCount, scorePercent, now); err != nil {
			return err
		}
		finalAnswers = merged

		mediaRefs, err = repo.GetMediaMap(ctx, collectMediaIDs(items))
		return err
	})
	if err != nil {
		return SubmitAttemptData{}, err
	}

	var xpAwarded int16
	var todayXP, dailyXPGoal, currentStreak int
	if s.activity != nil {
		setRef := attRow.SetID
		res, recErr := s.activity.Record(ctx, activity.RecordInput{
			UserID:          userID,
			Kind:            activity.KindListeningAttempt,
			RefID:           &setRef,
			XP:              XPListening,
			DedupByLocalDay: true,
			OccurredAt:      now,
		})
		if recErr != nil {
			return SubmitAttemptData{}, recErr
		}
		xpAwarded = res.XPAwarded
		todayXP = res.TodayXP
		dailyXPGoal = res.DailyXPGoal
		currentStreak = res.CurrentStreak
	}

	reviewItems := make([]AttemptReviewItem, 0, len(items))
	for _, it := range items {
		var selected *int16
		isCorrect := false
		if ans, ok := finalAnswers[it.ID]; ok {
			sel := ans.SelectedIndex
			selected = &sel
			isCorrect = ans.IsCorrect
		}
		reviewItems = append(reviewItems, AttemptReviewItem{
			ID:                it.ID,
			ItemType:          it.ItemType,
			OrderIndex:        it.OrderIndex,
			PromptText:        it.PromptText,
			QuestionPosition:  it.QuestionPosition,
			AudioURL:          s.mediaURL(mediaRefs, it.AudioMediaID),
			SituationImageURL: s.mediaURL(mediaRefs, it.SituationImageMediaID),
			Options:           s.buildStudentOptions(it.Options, mediaRefs),
			SelectedIndex:     selected,
			IsCorrect:         isCorrect,
			CorrectIndex:      it.CorrectIndex,
			Script:            it.Script,
			ExplanationHTML:   it.ExplanationHTML,
		})
		if s.mistakeRecorder != nil && attRow.Mode == AttemptModeSimulation {
			_ = s.mistakeRecorder.RecordListeningAnswer(ctx, userID, it.ID, attRow.SetLevel, it.ItemType, isCorrect)
		}
	}

	return SubmitAttemptData{
		AttemptID:     attemptID,
		SetID:         attRow.SetID,
		Mode:          attRow.Mode,
		TotalItems:    len(items),
		CorrectCount:  correctCount,
		ScorePercent:  scorePercent,
		StartedAt:     attRow.StartedAt,
		SubmittedAt:   now,
		Items:         reviewItems,
		XPAwarded:     xpAwarded,
		TodayXP:       todayXP,
		DailyXPGoal:   dailyXPGoal,
		CurrentStreak: currentStreak,
	}, nil
}

func (s *service) GetAttemptDetail(ctx context.Context, userID, attemptID uuid.UUID) (AttemptDetailData, error) {
	att, err := s.repo.GetAttempt(ctx, attemptID, userID)
	if err != nil {
		return AttemptDetailData{}, err
	}
	if att.LevelID != uuid.Nil {
		allowed, err := s.levelAccess.CanAccessLevel(ctx, userID, att.LevelID)
		if err != nil {
			return AttemptDetailData{}, err
		}
		if !allowed {
			return AttemptDetailData{}, ErrLevelAccessRequired
		}
	}
	items, err := s.repo.ListItemsBySetID(ctx, att.SetID)
	if err != nil {
		return AttemptDetailData{}, err
	}
	mediaRefs, err := s.repo.GetMediaMap(ctx, collectMediaIDs(items))
	if err != nil {
		return AttemptDetailData{}, err
	}
	answers, err := s.repo.ListAnswersByAttemptID(ctx, attemptID)
	if err != nil {
		return AttemptDetailData{}, err
	}
	ansByItem := make(map[uuid.UUID]AnswerRow, len(answers))
	for _, a := range answers {
		ansByItem[a.ItemID] = a
	}

	out := AttemptDetailData{
		AttemptID:    att.ID,
		SetID:        att.SetID,
		Title:        att.SetTitle,
		Level:        att.SetLevel,
		ItemType:     att.SetItemType,
		Mode:         att.Mode,
		TotalItems:   att.TotalItems,
		CorrectCount: att.CorrectCount,
		ScorePercent: att.ScorePercent,
		StartedAt:    att.StartedAt,
		SubmittedAt:  att.SubmittedAt,
	}

	if att.SubmittedAt == nil {
		// In-progress attempt: do NOT reveal correct_index, script, or explanation_html.
		active := make([]StudentAttemptItem, 0, len(items))
		for _, it := range items {
			var selected *int16
			if ans, ok := ansByItem[it.ID]; ok {
				sel := ans.SelectedIndex
				selected = &sel
			}
			active = append(active, StudentAttemptItem{
				ID:                it.ID,
				ItemType:          it.ItemType,
				OrderIndex:        it.OrderIndex,
				PromptText:        it.PromptText,
				QuestionPosition:  it.QuestionPosition,
				AudioURL:          s.mediaURL(mediaRefs, it.AudioMediaID),
				SituationImageURL: s.mediaURL(mediaRefs, it.SituationImageMediaID),
				Options:           s.buildStudentOptions(it.Options, mediaRefs),
				SelectedIndex:     selected,
			})
		}
		out.Items = active
	} else {
		review := make([]AttemptReviewItem, 0, len(items))
		for _, it := range items {
			var selected *int16
			isCorrect := false
			if ans, ok := ansByItem[it.ID]; ok {
				sel := ans.SelectedIndex
				selected = &sel
				isCorrect = ans.IsCorrect
			}
			review = append(review, AttemptReviewItem{
				ID:                it.ID,
				ItemType:          it.ItemType,
				OrderIndex:        it.OrderIndex,
				PromptText:        it.PromptText,
				QuestionPosition:  it.QuestionPosition,
				AudioURL:          s.mediaURL(mediaRefs, it.AudioMediaID),
				SituationImageURL: s.mediaURL(mediaRefs, it.SituationImageMediaID),
				Options:           s.buildStudentOptions(it.Options, mediaRefs),
				SelectedIndex:     selected,
				IsCorrect:         isCorrect,
				CorrectIndex:      it.CorrectIndex,
				Script:            it.Script,
				ExplanationHTML:   it.ExplanationHTML,
			})
		}
		out.ReviewItems = review
	}

	return out, nil
}

func (s *service) ListVoices() []VoiceInfo {
	out := make([]VoiceInfo, len(SupportedVoices))
	copy(out, SupportedVoices)
	return out
}

func (s *service) UploadImage(ctx context.Context, userID uuid.UUID, filename, contentType string, source io.Reader) (Media, error) {
	if s.storage == nil || !s.storage.Enabled() {
		return Media{}, ErrServiceUnavailable
	}
	data, mimeType, ext, err := ValidateImageMedia(filename, contentType, source)
	if err != nil {
		return Media{}, err
	}
	mediaID := uuid.New()
	objectPath := fmt.Sprintf("images/%s%s", mediaID.String(), ext)
	if err := s.storage.Upload(ctx, s.imageBucket, objectPath, mimeType, bytes.NewReader(data)); err != nil {
		if errors.Is(err, supabasestorage.ErrDisabled) {
			return Media{}, ErrServiceUnavailable
		}
		return Media{}, ErrUpstreamFailure
	}
	m := Media{
		ID:         mediaID,
		Kind:       "image",
		URL:        s.storage.PublicURL(s.imageBucket, objectPath),
		MIMEType:   mimeType,
		SizeBytes:  int64(len(data)),
		Bucket:     s.imageBucket,
		ObjectPath: objectPath,
		UploadedBy: userID,
		Status:     "ready",
	}
	if err := s.repo.InsertMedia(ctx, m); err != nil {
		return Media{}, err
	}
	return m, nil
}

func (s *service) ListAdminSets(ctx context.Context, f SetFilter) ([]AdminSetSummary, utils.PaginationMeta, error) {
	if err := f.Validate(true); err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	items, total, err := s.repo.ListAdminSetsPaginated(ctx, f)
	if err != nil {
		return nil, utils.PaginationMeta{}, err
	}
	return items, utils.BuildPaginationMeta(f.Pagination, total), nil
}

func (s *service) hydrateAdminSet(ctx context.Context, repo Repository, setID uuid.UUID) (AdminSetDetail, error) {
	summary, err := repo.GetAdminSetSummary(ctx, setID)
	if err != nil {
		return AdminSetDetail{}, err
	}
	items, err := repo.ListItemsBySetID(ctx, setID)
	if err != nil {
		return AdminSetDetail{}, err
	}
	refs, err := repo.GetMediaMap(ctx, collectMediaIDs(items))
	if err != nil {
		return AdminSetDetail{}, err
	}
	summary.ItemCount = len(items)
	return AdminSetDetail{
		AdminSetSummary: summary,
		Items:           s.buildAdminItems(items, refs),
	}, nil
}

func (s *service) GetAdminSetDetail(ctx context.Context, setID uuid.UUID) (AdminSetDetail, error) {
	return s.hydrateAdminSet(ctx, s.repo, setID)
}

func prepareStoredItems(in SetInput, existingByID map[uuid.UUID]StoredItem) []StoredItem {
	items := make([]StoredItem, 0, len(in.Items))
	for i, it := range in.Items {
		id := uuid.New()
		var prev StoredItem
		hasPrev := false
		if it.ID != nil {
			id = *it.ID
			if p, ok := existingByID[id]; ok {
				prev = p
				hasPrev = true
			}
		}

		newScriptHash := ComputeScriptHash(it.Script)
		var audioMediaID *uuid.UUID
		storedScriptHash := ""
		if hasPrev && prev.AudioMediaID != nil && prev.ScriptHash == newScriptHash {
			audioMediaID = prev.AudioMediaID
			storedScriptHash = prev.ScriptHash
		}

		prevOptByIndex := make(map[int]StoredOption)
		if hasPrev {
			for _, po := range prev.Options {
				prevOptByIndex[po.Index] = po
			}
		}

		opts := make([]StoredOption, 0, len(it.Options))
		for j, o := range it.Options {
			so := StoredOption{
				Index:        j,
				Label:        o.Label,
				ImageMediaID: o.ImageMediaID,
				ScriptText:   o.ScriptText,
				Voice:        o.Voice,
			}
			if o.ScriptText != "" {
				optHash := ComputeOptionScriptHash(o.Voice, o.ScriptText)
				if po, ok := prevOptByIndex[j]; ok && po.AudioMediaID != nil && po.ScriptHash == optHash {
					so.AudioMediaID = po.AudioMediaID
					so.ScriptHash = po.ScriptHash
				}
			}
			opts = append(opts, so)
		}

		items = append(items, StoredItem{
			ID:                    id,
			ItemType:              it.ItemType,
			OrderIndex:            i + 1,
			PromptText:            it.PromptText,
			QuestionPosition:      it.QuestionPosition,
			Script:                it.Script,
			ScriptHash:            storedScriptHash,
			AudioMediaID:          audioMediaID,
			SituationImageMediaID: it.SituationImageMediaID,
			Options:               opts,
			CorrectIndex:          it.CorrectIndex,
			ExplanationHTML:       it.ExplanationHTML,
		})
	}
	return items
}

func (s *service) renderAndUploadMP3(ctx context.Context, userID, setID uuid.UUID, turns []ScriptTurn) (Media, error) {
	if s.tts == nil || !s.tts.Enabled() || s.storage == nil || !s.storage.Enabled() {
		return Media{}, ErrServiceUnavailable
	}
	ssml, err := BuildSSML(turns)
	if err != nil {
		return Media{}, FieldErrors{"script": err.Error()}
	}
	audioBytes, err := s.tts.RenderSSML(ctx, ssml)
	if err != nil {
		return Media{}, err
	}
	mediaID := uuid.New()
	objectPath := fmt.Sprintf("audio/%s/%s.mp3", setID.String(), mediaID.String())
	if err := s.storage.Upload(ctx, s.audioBucket, objectPath, "audio/mpeg", bytes.NewReader(audioBytes)); err != nil {
		if errors.Is(err, supabasestorage.ErrDisabled) {
			return Media{}, ErrServiceUnavailable
		}
		return Media{}, ErrUpstreamFailure
	}
	return Media{
		ID:         mediaID,
		Kind:       "audio",
		URL:        s.storage.PublicURL(s.audioBucket, objectPath),
		MIMEType:   "audio/mpeg",
		SizeBytes:  int64(len(audioBytes)),
		Bucket:     s.audioBucket,
		ObjectPath: objectPath,
		UploadedBy: userID,
		Status:     "ready",
	}, nil
}

// renderMissingAudio renders only items & audio options whose audio_media_id is nil or whose script_hash changed.
// Newly uploaded Media records are returned so they can be inserted atomically inside the DB transaction.
func (s *service) renderMissingAudio(ctx context.Context, userID, setID uuid.UUID, items []StoredItem) (newMedia []Media, rendered int, skipped int, err error) {
	newMedia = make([]Media, 0)
	for i := range items {
		it := &items[i]
		if len(it.Script) > 0 {
			wantHash := ComputeScriptHash(it.Script)
			if it.AudioMediaID != nil && it.ScriptHash == wantHash {
				skipped++
			} else {
				m, renderErr := s.renderAndUploadMP3(ctx, userID, setID, it.Script)
				if renderErr != nil {
					return nil, 0, 0, renderErr
				}
				idCopy := m.ID
				it.AudioMediaID = &idCopy
				it.ScriptHash = wantHash
				newMedia = append(newMedia, m)
				rendered++
			}
		}

		for j := range it.Options {
			opt := &it.Options[j]
			if opt.ScriptText == "" {
				continue
			}
			wantOptHash := ComputeOptionScriptHash(opt.Voice, opt.ScriptText)
			if opt.AudioMediaID != nil && opt.ScriptHash == wantOptHash {
				skipped++
			} else {
				m, renderErr := s.renderAndUploadMP3(ctx, userID, setID, []ScriptTurn{
					{Speaker: "Option", Voice: opt.Voice, Text: opt.ScriptText},
				})
				if renderErr != nil {
					return nil, 0, 0, renderErr
				}
				idCopy := m.ID
				opt.AudioMediaID = &idCopy
				opt.ScriptHash = wantOptHash
				newMedia = append(newMedia, m)
				rendered++
			}
		}
	}
	return newMedia, rendered, skipped, nil
}

func (s *service) CreateSet(ctx context.Context, userID uuid.UUID, in SetInput) (AdminSetDetail, error) {
	if err := in.Validate(false); err != nil {
		return AdminSetDetail{}, err
	}
	setID := uuid.New()
	items := prepareStoredItems(in, nil)

	var newMedia []Media
	if in.IsPublished {
		var err error
		newMedia, _, _, err = s.renderMissingAudio(ctx, userID, setID, items)
		if err != nil {
			return AdminSetDetail{}, err
		}
	}

	var created AdminSetDetail
	err := s.execTx(ctx, func(repo Repository) error {
		levelID, err := repo.ResolveLevelID(ctx, in.Level, in.LevelID)
		if err != nil {
			return err
		}
		for _, m := range newMedia {
			if err := repo.InsertMedia(ctx, m); err != nil {
				return err
			}
		}
		if err := repo.CreateSetAndItems(ctx, setID, levelID, in, items); err != nil {
			return err
		}
		created, err = s.hydrateAdminSet(ctx, repo, setID)
		return err
	})
	return created, err
}

func (s *service) UpdateSet(ctx context.Context, userID, setID uuid.UUID, in SetInput) (AdminSetDetail, error) {
	if err := in.Validate(true); err != nil {
		return AdminSetDetail{}, err
	}

	// Pre-check existing set & items so TTS rendering happens outside the DB lock
	// while still validating version optimistically inside the transaction.
	existingSummary, err := s.repo.GetAdminSetSummary(ctx, setID)
	if err != nil {
		return AdminSetDetail{}, err
	}
	if existingSummary.Version != in.Version {
		return AdminSetDetail{}, ErrConflict
	}
	existingItems, err := s.repo.ListItemsBySetID(ctx, setID)
	if err != nil {
		return AdminSetDetail{}, err
	}
	existingByID := make(map[uuid.UUID]StoredItem, len(existingItems))
	for _, it := range existingItems {
		existingByID[it.ID] = it
	}
	fieldErrs := FieldErrors{}
	for i, it := range in.Items {
		if it.ID != nil {
			if _, ok := existingByID[*it.ID]; !ok {
				fieldErrs[fmt.Sprintf("items.%d.id", i)] = "ID soal tidak ditemukan pada set choukai ini."
			}
		}
	}
	if len(fieldErrs) > 0 {
		return AdminSetDetail{}, fieldErrs
	}

	items := prepareStoredItems(in, existingByID)
	var newMedia []Media
	if in.IsPublished {
		newMedia, _, _, err = s.renderMissingAudio(ctx, userID, setID, items)
		if err != nil {
			return AdminSetDetail{}, err
		}
	}

	var updated AdminSetDetail
	err = s.execTx(ctx, func(repo Repository) error {
		currentVersion, err := repo.LockSetVersion(ctx, setID)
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
		for _, m := range newMedia {
			if err := repo.InsertMedia(ctx, m); err != nil {
				return err
			}
		}
		if err := repo.UpdateSetAndItems(ctx, setID, levelID, in, items); err != nil {
			return err
		}
		updated, err = s.hydrateAdminSet(ctx, repo, setID)
		return err
	})
	return updated, err
}

func (s *service) DeleteSet(ctx context.Context, setID uuid.UUID) error {
	return s.execTx(ctx, func(repo Repository) error {
		return repo.DeleteSet(ctx, setID)
	})
}

func (s *service) RenderSetAudio(ctx context.Context, userID, setID uuid.UUID) (RenderAudioData, error) {
	if _, err := s.repo.GetAdminSetSummary(ctx, setID); err != nil {
		return RenderAudioData{}, err
	}
	items, err := s.repo.ListItemsBySetID(ctx, setID)
	if err != nil {
		return RenderAudioData{}, err
	}

	newMedia, rendered, skipped, err := s.renderMissingAudio(ctx, userID, setID, items)
	if err != nil {
		return RenderAudioData{}, err
	}

	var detail AdminSetDetail
	err = s.execTx(ctx, func(repo Repository) error {
		for _, m := range newMedia {
			if err := repo.InsertMedia(ctx, m); err != nil {
				return err
			}
		}
		if rendered > 0 {
			for _, it := range items {
				if err := repo.UpdateItemAudio(ctx, it.ID, it.ScriptHash, it.AudioMediaID, it.Options); err != nil {
					return err
				}
			}
		}
		detail, err = s.hydrateAdminSet(ctx, repo, setID)
		return err
	})
	if err != nil {
		return RenderAudioData{}, err
	}
	return RenderAudioData{
		Set:           detail,
		RenderedCount: rendered,
		SkippedCount:  skipped,
	}, nil
}
