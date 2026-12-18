package jlpt

import (
	"context"
	"fmt"
	"math"
	"time"

	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type PlacementService interface {
	GetStatus(ctx context.Context, userID uuid.UUID) (PlacementStatusData, error)
	DismissOnboarding(ctx context.Context, userID uuid.UUID) (DismissOnboardingData, error)
	StartOrResumeAttempt(ctx context.Context, userID uuid.UUID) (PlacementAttemptDetail, bool, error)
	GetAttemptDetail(ctx context.Context, userID, attemptID uuid.UUID) (PlacementAttemptDetail, error)
	SubmitStage(ctx context.Context, userID, attemptID uuid.UUID, stageCode PlacementStage, req SubmitPlacementStageRequest) (SubmitPlacementStageData, error)
	AbandonAttempt(ctx context.Context, userID, attemptID uuid.UUID) (AbandonPlacementData, error)
}

type placementService struct {
	tx       db.WithTx
	repo     PlacementRepository
	jlptRepo Repository
	mistakes MistakesService
	storage  listening.MediaStorage
	clock    func() time.Time
}

func NewPlacementService(
	tx db.WithTx,
	repo PlacementRepository,
	jlptRepo Repository,
	mistakes MistakesService,
	storage listening.MediaStorage,
) PlacementService {
	return &placementService{
		tx:       tx,
		repo:     repo,
		jlptRepo: jlptRepo,
		mistakes: mistakes,
		storage:  storage,
		clock:    time.Now,
	}
}

func (s *placementService) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

func (s *placementService) execTx(ctx context.Context, fn func(pRepo PlacementRepository, jRepo Repository) error) error {
	if s.tx != nil {
		return s.tx.Exec(ctx, func(tx pgx.Tx) error {
			return fn(s.repo.UseTx(tx), s.jlptRepo.UseTx(tx))
		})
	}
	return fn(s.repo, s.jlptRepo)
}

func (s *placementService) mediaURL(refs map[uuid.UUID]MediaRef, id *uuid.UUID) string {
	if id == nil || s.storage == nil {
		return ""
	}
	ref, ok := refs[*id]
	if !ok {
		return ""
	}
	return s.storage.PublicURL(ref.Bucket, ref.ObjectPath)
}

// selectMixedStageQuestions picks up to PlacementStageTargetCount (10) questions balanced across sections.
func selectMixedStageQuestions(pool []StoredQuestion, limit int) []uuid.UUID {
	if len(pool) <= limit {
		ids := make([]uuid.UUID, len(pool))
		for i, q := range pool {
			ids[i] = q.ID
		}
		return ids
	}
	order := []Section{SectionMojiGoi, SectionBunpou, SectionDokkai, SectionChoukai}
	buckets := make(map[Section][]uuid.UUID, 4)
	for _, q := range pool {
		buckets[q.Section] = append(buckets[q.Section], q.ID)
	}
	selected := make([]uuid.UUID, 0, limit)
	for len(selected) < limit {
		progressed := false
		for _, sec := range order {
			if len(buckets[sec]) > 0 && len(selected) < limit {
				selected = append(selected, buckets[sec][0])
				buckets[sec] = buckets[sec][1:]
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	return selected
}

func (s *placementService) GetStatus(ctx context.Context, userID uuid.UUID) (PlacementStatusData, error) {
	now := s.now()
	profile, err := s.repo.GetUserPlacementProfile(ctx, userID)
	if err != nil {
		return PlacementStatusData{}, err
	}
	availStages, err := s.repo.GetAvailablePlacementStages(ctx)
	if err != nil {
		return PlacementStatusData{}, err
	}
	inProg, hasInProg, err := s.repo.GetInProgressPlacementAttempt(ctx, userID)
	if err != nil {
		return PlacementStatusData{}, err
	}
	latestCompleted, hasCompleted, err := s.repo.GetLatestCompletedPlacementAttempt(ctx, userID)
	if err != nil {
		return PlacementStatusData{}, err
	}

	var inProgID, latestCompletedID *uuid.UUID
	if hasInProg {
		id := inProg.ID
		inProgID = &id
	}
	var nextAvail *time.Time
	var cooldownRem int64
	canStart := len(availStages) > 0
	if hasCompleted {
		id := latestCompleted.ID
		latestCompletedID = &id
		if latestCompleted.CompletedAt != nil {
			availAt := latestCompleted.CompletedAt.Add(PlacementCooldownDuration)
			if now.Before(availAt) {
				nextAvail = &availAt
				cooldownRem = int64(math.Ceil(availAt.Sub(now).Seconds()))
				if !hasInProg {
					canStart = false
				}
			}
		}
	}

	return PlacementStatusData{
		PlacementLevel:           profile.PlacementLevel,
		PlacementCompletedAt:     profile.PlacementCompletedAt,
		OnboardingDismissedAt:    profile.OnboardingDismissedAt,
		ShouldPromptOnboarding:   profile.PlacementCompletedAt == nil && profile.OnboardingDismissedAt == nil && len(availStages) > 0,
		CanStart:                 canStart,
		CooldownRemainingSeconds: cooldownRem,
		NextAvailableAt:          nextAvail,
		InProgressAttemptID:      inProgID,
		LatestCompletedAttemptID: latestCompletedID,
		AvailableStages:          availStages,
		ServerNow:                now,
	}, nil
}

func (s *placementService) DismissOnboarding(ctx context.Context, userID uuid.UUID) (DismissOnboardingData, error) {
	now := s.now()
	if err := s.repo.DismissPlacementOnboarding(ctx, userID, now); err != nil {
		return DismissOnboardingData{}, err
	}
	return DismissOnboardingData{DismissedAt: now}, nil
}

func (s *placementService) buildActiveStage(
	ctx context.Context,
	jRepo Repository,
	stage StoredPlacementStageAttempt,
) (*PlacementActiveStage, error) {
	qMap, err := jRepo.GetQuestionsByIDs(ctx, stage.QuestionIDs)
	if err != nil {
		return nil, err
	}
	sgIDs := make([]uuid.UUID, 0)
	sgSeen := make(map[uuid.UUID]struct{})
	mediaIDs := make([]uuid.UUID, 0)
	orderedQs := make([]StoredQuestion, 0, len(stage.QuestionIDs))
	for _, qid := range stage.QuestionIDs {
		q, ok := qMap[qid]
		if !ok {
			continue
		}
		orderedQs = append(orderedQs, q)
		if q.StimulusGroupID != nil {
			if _, seen := sgSeen[*q.StimulusGroupID]; !seen {
				sgSeen[*q.StimulusGroupID] = struct{}{}
				sgIDs = append(sgIDs, *q.StimulusGroupID)
			}
		}
		if q.AudioMediaID != nil {
			mediaIDs = append(mediaIDs, *q.AudioMediaID)
		}
		if q.ImageMediaID != nil {
			mediaIDs = append(mediaIDs, *q.ImageMediaID)
		}
		for _, o := range q.Options {
			if o.ImageMediaID != nil {
				mediaIDs = append(mediaIDs, *o.ImageMediaID)
			}
			if o.AudioMediaID != nil {
				mediaIDs = append(mediaIDs, *o.AudioMediaID)
			}
		}
	}

	sgMap, err := jRepo.GetStimulusGroupsByIDs(ctx, sgIDs)
	if err != nil {
		return nil, err
	}
	for _, sg := range sgMap {
		if sg.ImageMediaID != nil {
			mediaIDs = append(mediaIDs, *sg.ImageMediaID)
		}
		if sg.AudioMediaID != nil {
			mediaIDs = append(mediaIDs, *sg.AudioMediaID)
		}
	}
	refs, err := jRepo.GetMediaByIDs(ctx, mediaIDs)
	if err != nil {
		return nil, err
	}

	stimuli := make([]StudentStimulusGroup, 0, len(sgIDs))
	for _, id := range sgIDs {
		if sg, ok := sgMap[id]; ok {
			stimuli = append(stimuli, StudentStimulusGroup{
				ID:          sg.ID,
				Title:       sg.Title,
				ContentHTML: sg.ContentHTML,
				ImageURL:    s.mediaURL(refs, sg.ImageMediaID),
				AudioURL:    s.mediaURL(refs, sg.AudioMediaID),
			})
		}
	}

	// Zero answer leakage: StudentExamQuestion omits correct_index, explanation_html, audio_script, is_correct
	questions := make([]StudentExamQuestion, len(orderedQs))
	for i, q := range orderedQs {
		opts := make([]StudentOption, len(q.Options))
		for j, o := range q.Options {
			opts[j] = StudentOption{
				Index:    o.Index,
				Label:    o.Label,
				ImageURL: s.mediaURL(refs, o.ImageMediaID),
				AudioURL: s.mediaURL(refs, o.AudioMediaID),
			}
		}
		questions[i] = StudentExamQuestion{
			QuestionID:      q.ID,
			OrderIndex:      i,
			Section:         q.Section,
			MondaiType:      q.MondaiType,
			StimulusGroupID: q.StimulusGroupID,
			PromptText:      q.PromptText,
			PromptHTML:      q.PromptHTML,
			NarabekaeSlots:  q.NarabekaeSlots,
			AudioURL:        s.mediaURL(refs, q.AudioMediaID),
			AudioPauseSec:   q.AudioPauseSec,
			ImageURL:        s.mediaURL(refs, q.ImageMediaID),
			Options:         opts,
		}
	}

	return &PlacementActiveStage{
		StageAttemptID: stage.ID,
		StageCode:      stage.StageCode,
		StageOrder:     stage.StageOrder,
		Title:          stage.StageCode.Title(),
		StimulusGroups: stimuli,
		Questions:      questions,
	}, nil
}

func (s *placementService) buildAttemptDetail(
	ctx context.Context,
	pRepo PlacementRepository,
	jRepo Repository,
	att StoredPlacementAttempt,
	stages []StoredPlacementStageAttempt,
	availStages []PlacementStage,
) (PlacementAttemptDetail, error) {
	history := make([]PlacementStageHistoryItem, len(stages))
	var activeStage *PlacementActiveStage
	for i, st := range stages {
		history[i] = PlacementStageHistoryItem{
			StageCode:      st.StageCode,
			StageOrder:     st.StageOrder,
			Status:         st.Status,
			TotalQuestions: st.TotalQuestions,
			CorrectCount:   st.CorrectCount,
			AccuracyPct:    st.AccuracyPct,
			StartedAt:      st.StartedAt,
			SubmittedAt:    st.SubmittedAt,
		}
		if att.Status == PlacementStatusInProgress && st.Status == PlacementStageInProgress && activeStage == nil {
			as, err := s.buildActiveStage(ctx, jRepo, st)
			if err != nil {
				return PlacementAttemptDetail{}, err
			}
			activeStage = as
		}
	}

	var result *PlacementResultData
	if att.Status == PlacementStatusCompleted {
		_, _, summaryText := DeterminePlacementLevels(att.HighestPassedStage)
		recCourse, _ := pRepo.FindRecommendedCourseByLevel(ctx, att.RecommendedLevel)
		compAt := att.StartedAt
		if att.CompletedAt != nil {
			compAt = *att.CompletedAt
		}
		result = &PlacementResultData{
			CurrentLevel:         att.CurrentLevel,
			RecommendedLevel:     att.RecommendedLevel,
			IsRecommendationOnly: true,
			SummaryText:          summaryText,
			RecommendedCourse:    recCourse,
			SkillBreakdown:       att.SkillBreakdown,
			WeakModuleCTAs:       BuildWeakModuleCTAs(att.SkillBreakdown),
			CompletedAt:          compAt,
		}
	}

	return PlacementAttemptDetail{
		AttemptID:        att.ID,
		Status:           att.Status,
		CurrentStage:     att.CurrentStage,
		AvailableStages:  availStages,
		PassThresholdPct: PlacementPassThresholdPct,
		StartedAt:        att.StartedAt,
		CompletedAt:      att.CompletedAt,
		StageHistory:     history,
		ActiveStage:      activeStage,
		Result:           result,
	}, nil
}

func (s *placementService) StartOrResumeAttempt(ctx context.Context, userID uuid.UUID) (PlacementAttemptDetail, bool, error) {
	now := s.now()
	var detail PlacementAttemptDetail
	var createdNew bool

	err := s.execTx(ctx, func(pRepo PlacementRepository, jRepo Repository) error {
		availStages, err := pRepo.GetAvailablePlacementStages(ctx)
		if err != nil {
			return err
		}

		// 1. Resume existing in_progress attempt if any
		if existing, ok, err := pRepo.GetInProgressPlacementAttempt(ctx, userID); err != nil {
			return err
		} else if ok {
			stages, err := pRepo.GetPlacementStageAttempts(ctx, existing.ID)
			if err != nil {
				return err
			}
			detail, err = s.buildAttemptDetail(ctx, pRepo, jRepo, existing, stages, availStages)
			createdNew = false
			return err
		}

		if len(availStages) == 0 {
			return ErrNotFound
		}

		// 2. Enforce 7-day cooldown against latest COMPLETED attempt (abandoned does not trigger cooldown)
		if latest, ok, err := pRepo.GetLatestCompletedPlacementAttempt(ctx, userID); err != nil {
			return err
		} else if ok && latest.CompletedAt != nil && now.Before(latest.CompletedAt.Add(PlacementCooldownDuration)) {
			return ErrPlacementCooldown
		}

		firstStageCode := availStages[0]
		pool, err := pRepo.ListPlacementPoolByStage(ctx, firstStageCode)
		if err != nil {
			return err
		}
		if len(pool) == 0 {
			return ErrNotFound
		}
		qIDs := selectMixedStageQuestions(pool, PlacementStageTargetCount)

		att := StoredPlacementAttempt{
			ID:           uuid.New(),
			UserID:       userID,
			Status:       PlacementStatusInProgress,
			CurrentStage: firstStageCode,
			StartedAt:    now,
		}
		firstStage := StoredPlacementStageAttempt{
			ID:             uuid.New(),
			AttemptID:      att.ID,
			StageCode:      firstStageCode,
			StageOrder:     0,
			QuestionIDs:    qIDs,
			Status:         PlacementStageInProgress,
			TotalQuestions: len(qIDs),
			StartedAt:      now,
		}
		if err := pRepo.CreatePlacementAttempt(ctx, att, firstStage); err != nil {
			return err
		}

		detail, err = s.buildAttemptDetail(ctx, pRepo, jRepo, att, []StoredPlacementStageAttempt{firstStage}, availStages)
		createdNew = true
		return err
	})
	return detail, createdNew, err
}

func (s *placementService) GetAttemptDetail(ctx context.Context, userID, attemptID uuid.UUID) (PlacementAttemptDetail, error) {
	att, err := s.repo.GetPlacementAttempt(ctx, attemptID, userID)
	if err != nil {
		return PlacementAttemptDetail{}, err
	}
	stages, err := s.repo.GetPlacementStageAttempts(ctx, att.ID)
	if err != nil {
		return PlacementAttemptDetail{}, err
	}
	availStages, err := s.repo.GetAvailablePlacementStages(ctx)
	if err != nil {
		return PlacementAttemptDetail{}, err
	}
	return s.buildAttemptDetail(ctx, s.repo, s.jlptRepo, att, stages, availStages)
}

func (s *placementService) computeSkillBreakdown(
	ctx context.Context,
	pRepo PlacementRepository,
	jRepo Repository,
	attemptID uuid.UUID,
	stages []StoredPlacementStageAttempt,
) ([]PlacementSkillStat, error) {
	answers, err := pRepo.GetPlacementAnswers(ctx, attemptID)
	if err != nil {
		return nil, err
	}
	stageByID := make(map[uuid.UUID]PlacementStage, len(stages))
	for _, st := range stages {
		stageByID[st.ID] = st.StageCode
	}
	qIDs := make([]uuid.UUID, 0, len(answers))
	for _, a := range answers {
		qIDs = append(qIDs, a.QuestionID)
	}
	qMap, err := jRepo.GetQuestionsByIDs(ctx, qIDs)
	if err != nil {
		return nil, err
	}

	type acc struct {
		total   int
		correct int
	}
	bySkill := make(map[string]*acc)
	skillOrder := []string{"kana", string(SectionMojiGoi), string(SectionBunpou), string(SectionDokkai), string(SectionChoukai)}
	for _, a := range answers {
		skill := ""
		if stageByID[a.StageAttemptID] == StageKana {
			skill = "kana"
		} else if q, ok := qMap[a.QuestionID]; ok {
			skill = string(q.Section)
		}
		if skill == "" {
			continue
		}
		if bySkill[skill] == nil {
			bySkill[skill] = &acc{}
		}
		bySkill[skill].total++
		if a.IsCorrect {
			bySkill[skill].correct++
		}
	}

	out := make([]PlacementSkillStat, 0, len(skillOrder))
	for _, sk := range skillOrder {
		a := bySkill[sk]
		if a == nil || a.total == 0 {
			continue
		}
		label, _, _ := SkillLabelAndRoute(sk)
		pct := math.Round(float64(a.correct)*1000.0/float64(a.total)) / 10.0
		out = append(out, PlacementSkillStat{
			Skill:          sk,
			Label:          label,
			TotalAnswers:   a.total,
			CorrectAnswers: a.correct,
			AccuracyPct:    pct,
		})
	}
	return out, nil
}

func (s *placementService) SubmitStage(
	ctx context.Context,
	userID, attemptID uuid.UUID,
	stageCode PlacementStage,
	req SubmitPlacementStageRequest,
) (SubmitPlacementStageData, error) {
	if !stageCode.Valid() {
		return SubmitPlacementStageData{}, FieldErrors{"stageCode": "Tahap placement tidak valid."}
	}
	now := s.now()
	var out SubmitPlacementStageData
	type gradedPair struct {
		q         StoredQuestion
		isCorrect bool
	}
	var gradedForFaseB []gradedPair

	err := s.execTx(ctx, func(pRepo PlacementRepository, jRepo Repository) error {
		att, err := pRepo.GetPlacementAttempt(ctx, attemptID, userID)
		if err != nil {
			return err
		}
		if att.Status != PlacementStatusInProgress {
			return ErrStageLocked
		}
		stages, err := pRepo.GetPlacementStageAttempts(ctx, att.ID)
		if err != nil {
			return err
		}
		var activeStage *StoredPlacementStageAttempt
		for i := range stages {
			if stages[i].StageCode == stageCode && stages[i].Status == PlacementStageInProgress {
				activeStage = &stages[i]
				break
			}
		}
		if activeStage == nil {
			return ErrStageLocked
		}

		qMap, err := jRepo.GetQuestionsByIDs(ctx, activeStage.QuestionIDs)
		if err != nil {
			return err
		}
		ansByQ := make(map[uuid.UUID]int16, len(req.Answers))
		for _, a := range req.Answers {
			if _, ok := qMap[a.QuestionID]; !ok {
				return FieldErrors{"answers": fmt.Sprintf("Soal %s tidak termasuk dalam tahap %s.", a.QuestionID, stageCode)}
			}
			maxOpts := ExpectedOptionCount(qMap[a.QuestionID].MondaiType)
			if int(a.SelectedIndex) < 0 || int(a.SelectedIndex) >= maxOpts {
				return FieldErrors{"answers": "selected_index di luar jangkauan opsi soal."}
			}
			ansByQ[a.QuestionID] = a.SelectedIndex
		}

		totalQ := len(activeStage.QuestionIDs)
		correctCnt := 0
		gradedForFaseB = make([]gradedPair, 0, totalQ)
		for _, qid := range activeStage.QuestionIDs {
			q, ok := qMap[qid]
			if !ok {
				continue
			}
			sel, answered := ansByQ[qid]
			isCorrect := answered && sel == q.CorrectIndex
			if isCorrect {
				correctCnt++
			}
			if answered {
				if err := pRepo.UpsertPlacementAnswer(ctx, StoredPlacementAnswer{
					AttemptID:      att.ID,
					StageAttemptID: activeStage.ID,
					QuestionID:     qid,
					SelectedIndex:  sel,
					IsCorrect:      isCorrect,
					AnsweredAt:     now,
				}); err != nil {
					return err
				}
			}
			gradedForFaseB = append(gradedForFaseB, gradedPair{q: q, isCorrect: isCorrect})
		}

		passed, pct := StagePassed(correctCnt, totalQ)
		stageStatus := PlacementStageFailed
		if passed {
			stageStatus = PlacementStagePassed
		}
		if err := pRepo.UpdatePlacementStageResult(ctx, activeStage.ID, stageStatus, totalQ, correctCnt, pct, now); err != nil {
			return err
		}
		activeStage.Status = stageStatus
		activeStage.TotalQuestions = totalQ
		activeStage.CorrectCount = correctCnt
		activeStage.AccuracyPct = pct
		activeStage.SubmittedAt = &now

		highestPassed := att.HighestPassedStage
		if passed {
			st := stageCode
			highestPassed = &st
			att.HighestPassedStage = highestPassed
		}

		availStages, err := pRepo.GetAvailablePlacementStages(ctx)
		if err != nil {
			return err
		}

		// Determine if there is a next available stage when passed
		var nextStage *PlacementStage
		if passed {
			curOrder := stageCode.Order()
			for _, candidate := range availStages {
				if candidate.Order() > curOrder {
					c := candidate
					nextStage = &c
					break
				}
			}
		}

		attemptCompleted := false
		if nextStage != nil {
			pool, err := pRepo.ListPlacementPoolByStage(ctx, *nextStage)
			if err != nil {
				return err
			}
			if len(pool) > 0 {
				nextQIDs := selectMixedStageQuestions(pool, PlacementStageTargetCount)
				nextAttempt := StoredPlacementStageAttempt{
					ID:             uuid.New(),
					AttemptID:      att.ID,
					StageCode:      *nextStage,
					StageOrder:     len(stages),
					QuestionIDs:    nextQIDs,
					Status:         PlacementStageInProgress,
					TotalQuestions: len(nextQIDs),
					StartedAt:      now,
				}
				if err := pRepo.CreatePlacementStageAttempt(ctx, nextAttempt); err != nil {
					return err
				}
				if err := pRepo.UpdatePlacementAttemptProgress(ctx, att.ID, *nextStage, highestPassed); err != nil {
					return err
				}
				att.CurrentStage = *nextStage
				stages = append(stages, nextAttempt)
			} else {
				nextStage = nil
				attemptCompleted = true
			}
		} else {
			attemptCompleted = true
		}

		if attemptCompleted {
			breakdown, err := s.computeSkillBreakdown(ctx, pRepo, jRepo, att.ID, stages)
			if err != nil {
				return err
			}
			curLevel, recLevel, _ := DeterminePlacementLevels(highestPassed)
			if err := pRepo.CompletePlacementAttempt(ctx, att.ID, highestPassed, curLevel, recLevel, breakdown, now); err != nil {
				return err
			}
			if err := pRepo.UpdateUserPlacementResult(ctx, userID, curLevel, now); err != nil {
				return err
			}
			att.Status = PlacementStatusCompleted
			att.CurrentLevel = curLevel
			att.RecommendedLevel = recLevel
			att.SkillBreakdown = breakdown
			att.CompletedAt = &now
		}

		detail, err := s.buildAttemptDetail(ctx, pRepo, jRepo, att, stages, availStages)
		if err != nil {
			return err
		}
		out = SubmitPlacementStageData{
			StageCode:        stageCode,
			TotalQuestions:   totalQ,
			CorrectCount:     correctCnt,
			AccuracyPct:      pct,
			Passed:           passed,
			AttemptCompleted: attemptCompleted,
			NextStageCode:    nextStage,
			Attempt:          detail,
		}
		return nil
	})
	if err != nil {
		return SubmitPlacementStageData{}, err
	}

	// Fase B integration: capture wrong placement answers into mistake_items & log non-kana mondai telemetry
	if s.mistakes != nil {
		for _, gp := range gradedForFaseB {
			if stageCode == StageKana {
				if !gp.isCorrect {
					qCopy := gp.q
					qCopy.LevelCode = "KANA"
					_ = s.mistakes.RecordJLPTQuestionAnswer(ctx, userID, qCopy, ContextPlacement, false)
				}
			} else {
				_ = s.mistakes.RecordJLPTQuestionAnswer(ctx, userID, gp.q, ContextPlacement, gp.isCorrect)
			}
		}
	}

	return out, nil
}

func (s *placementService) AbandonAttempt(ctx context.Context, userID, attemptID uuid.UUID) (AbandonPlacementData, error) {
	att, err := s.repo.GetPlacementAttempt(ctx, attemptID, userID)
	if err != nil {
		return AbandonPlacementData{}, err
	}
	if att.Status != PlacementStatusInProgress {
		return AbandonPlacementData{}, ErrStageLocked
	}
	if err := s.repo.AbandonPlacementAttempt(ctx, att.ID); err != nil {
		return AbandonPlacementData{}, err
	}
	return AbandonPlacementData{
		AttemptID: att.ID,
		Status:    PlacementStatusAbandoned,
	}, nil
}
