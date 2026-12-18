package jlpt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type memPlacementRepo struct {
	jRepo    *memRepo
	profiles map[uuid.UUID]UserPlacementProfile
	attempts map[uuid.UUID]StoredPlacementAttempt
	stages   map[uuid.UUID][]StoredPlacementStageAttempt
	answers  map[uuid.UUID][]StoredPlacementAnswer
	courses  map[string]*PlacementCourseRecommendation
}

func newMemPlacementRepo(jRepo *memRepo) *memPlacementRepo {
	return &memPlacementRepo{
		jRepo:    jRepo,
		profiles: make(map[uuid.UUID]UserPlacementProfile),
		attempts: make(map[uuid.UUID]StoredPlacementAttempt),
		stages:   make(map[uuid.UUID][]StoredPlacementStageAttempt),
		answers:  make(map[uuid.UUID][]StoredPlacementAnswer),
		courses: map[string]*PlacementCourseRecommendation{
			"N5": {CourseID: uuid.New(), Slug: "jlpt-n5", Title: "Kursus JLPT N5", LevelCode: "N5"},
			"N4": {CourseID: uuid.New(), Slug: "jlpt-n4", Title: "Kursus JLPT N4", LevelCode: "N4"},
			"N3": {CourseID: uuid.New(), Slug: "jlpt-n3", Title: "Kursus JLPT N3", LevelCode: "N3"},
		},
	}
}

func (r *memPlacementRepo) UseTx(pgx.Tx) PlacementRepository { return r }

func (r *memPlacementRepo) GetUserPlacementProfile(_ context.Context, userID uuid.UUID) (UserPlacementProfile, error) {
	return r.profiles[userID], nil
}

func (r *memPlacementRepo) UpdateUserPlacementResult(_ context.Context, userID uuid.UUID, level string, completedAt time.Time) error {
	p := r.profiles[userID]
	l := level
	t := completedAt
	p.PlacementLevel = &l
	p.PlacementCompletedAt = &t
	r.profiles[userID] = p
	return nil
}

func (r *memPlacementRepo) DismissPlacementOnboarding(_ context.Context, userID uuid.UUID, dismissedAt time.Time) error {
	p := r.profiles[userID]
	t := dismissedAt
	p.OnboardingDismissedAt = &t
	r.profiles[userID] = p
	return nil
}

func (r *memPlacementRepo) GetAvailablePlacementStages(_ context.Context) ([]PlacementStage, error) {
	present := make(map[PlacementStage]bool)
	for _, q := range r.jRepo.questions {
		if q.Usage != UsagePlacement || !q.IsActive {
			continue
		}
		if NormalizeLevelCode(q.LevelCode) == "KANA" {
			present[StageKana] = true
		} else {
			st := PlacementStage(NormalizeLevelCode(q.LevelCode))
			if st.Valid() {
				present[st] = true
			}
		}
	}
	out := make([]PlacementStage, 0)
	for _, st := range OrderedPlacementStages {
		if present[st] {
			out = append(out, st)
		}
	}
	return out, nil
}

func (r *memPlacementRepo) ListPlacementPoolByStage(_ context.Context, stage PlacementStage) ([]StoredQuestion, error) {
	out := make([]StoredQuestion, 0)
	for _, q := range r.jRepo.questions {
		if q.Usage != UsagePlacement || !q.IsActive {
			continue
		}
		if stage == StageKana && NormalizeLevelCode(q.LevelCode) == "KANA" {
			out = append(out, q)
		} else if stage != StageKana && NormalizeLevelCode(q.LevelCode) == string(stage) {
			out = append(out, q)
		}
	}
	return out, nil
}

func (r *memPlacementRepo) GetInProgressPlacementAttempt(_ context.Context, userID uuid.UUID) (StoredPlacementAttempt, bool, error) {
	for _, a := range r.attempts {
		if a.UserID == userID && a.Status == PlacementStatusInProgress {
			return a, true, nil
		}
	}
	return StoredPlacementAttempt{}, false, nil
}

func (r *memPlacementRepo) GetLatestCompletedPlacementAttempt(_ context.Context, userID uuid.UUID) (StoredPlacementAttempt, bool, error) {
	var best StoredPlacementAttempt
	found := false
	for _, a := range r.attempts {
		if a.UserID == userID && a.Status == PlacementStatusCompleted && a.CompletedAt != nil {
			if !found || a.CompletedAt.After(*best.CompletedAt) {
				best = a
				found = true
			}
		}
	}
	return best, found, nil
}

func (r *memPlacementRepo) CreatePlacementAttempt(_ context.Context, att StoredPlacementAttempt, firstStage StoredPlacementStageAttempt) error {
	r.attempts[att.ID] = att
	r.stages[att.ID] = []StoredPlacementStageAttempt{firstStage}
	return nil
}

func (r *memPlacementRepo) GetPlacementAttempt(_ context.Context, attemptID, userID uuid.UUID) (StoredPlacementAttempt, error) {
	a, ok := r.attempts[attemptID]
	if !ok || a.UserID != userID {
		return StoredPlacementAttempt{}, ErrNotFound
	}
	return a, nil
}

func (r *memPlacementRepo) GetPlacementStageAttempts(_ context.Context, attemptID uuid.UUID) ([]StoredPlacementStageAttempt, error) {
	list := r.stages[attemptID]
	out := make([]StoredPlacementStageAttempt, len(list))
	copy(out, list)
	return out, nil
}

func (r *memPlacementRepo) CreatePlacementStageAttempt(_ context.Context, stage StoredPlacementStageAttempt) error {
	r.stages[stage.AttemptID] = append(r.stages[stage.AttemptID], stage)
	return nil
}

func (r *memPlacementRepo) UpdatePlacementStageResult(_ context.Context, stageAttemptID uuid.UUID, status PlacementStageStatus, totalQ, correctCnt int, accuracyPct float64, submittedAt time.Time) error {
	for aid, list := range r.stages {
		for i := range list {
			if list[i].ID == stageAttemptID {
				list[i].Status = status
				list[i].TotalQuestions = totalQ
				list[i].CorrectCount = correctCnt
				list[i].AccuracyPct = accuracyPct
				list[i].SubmittedAt = &submittedAt
				r.stages[aid] = list
				return nil
			}
		}
	}
	return ErrNotFound
}

func (r *memPlacementRepo) UpdatePlacementAttemptProgress(_ context.Context, attemptID uuid.UUID, currentStage PlacementStage, highestPassed *PlacementStage) error {
	a := r.attempts[attemptID]
	a.CurrentStage = currentStage
	a.HighestPassedStage = highestPassed
	r.attempts[attemptID] = a
	return nil
}

func (r *memPlacementRepo) CompletePlacementAttempt(_ context.Context, attemptID uuid.UUID, highestPassed *PlacementStage, currentLevel, recommendedLevel string, breakdown []PlacementSkillStat, completedAt time.Time) error {
	a := r.attempts[attemptID]
	a.Status = PlacementStatusCompleted
	a.HighestPassedStage = highestPassed
	a.CurrentLevel = currentLevel
	a.RecommendedLevel = recommendedLevel
	a.SkillBreakdown = breakdown
	a.CompletedAt = &completedAt
	r.attempts[attemptID] = a
	return nil
}

func (r *memPlacementRepo) AbandonPlacementAttempt(_ context.Context, attemptID uuid.UUID) error {
	a := r.attempts[attemptID]
	a.Status = PlacementStatusAbandoned
	r.attempts[attemptID] = a
	return nil
}

func (r *memPlacementRepo) UpsertPlacementAnswer(_ context.Context, ans StoredPlacementAnswer) error {
	r.answers[ans.AttemptID] = append(r.answers[ans.AttemptID], ans)
	return nil
}

func (r *memPlacementRepo) GetPlacementAnswers(_ context.Context, attemptID uuid.UUID) ([]StoredPlacementAnswer, error) {
	return r.answers[attemptID], nil
}

func (r *memPlacementRepo) FindRecommendedCourseByLevel(_ context.Context, levelCode string) (*PlacementCourseRecommendation, error) {
	return r.courses[NormalizeLevelCode(levelCode)], nil
}

// --- Tests ---

func TestPlacementSeedStagesProgressionCooldownAndFaseBIntegration(t *testing.T) {
	ctx := context.Background()
	jRepo := newMemRepo()
	pRepo := newMemPlacementRepo(jRepo)
	mRepo := newMemMistakesRepo()
	now := time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)

	jSvc := &service{repo: jRepo, levelAccess: denyAllLevelAccess{}, clock: func() time.Time { return now }}
	mSvc := &mistakesService{repo: mRepo, clock: func() time.Time { return now }}
	pSvc := &placementService{
		repo:     pRepo,
		jlptRepo: jRepo,
		mistakes: mSvc,
		clock:    func() time.Time { return now },
	}

	// Also seed mock packages to verify mock questions NEVER leak into placement pools
	if _, err := SeedStarterPackages(ctx, jSvc, jRepo); err != nil {
		t.Fatal(err)
	}
	pSum1, err := SeedStarterPlacementPools(ctx, jSvc, pRepo)
	if err != nil || len(pSum1.CreatedStages) != 3 {
		t.Fatalf("SeedStarterPlacementPools failed: %+v err=%v", pSum1, err)
	}
	// Idempotent second run
	pSum2, err := SeedStarterPlacementPools(ctx, jSvc, pRepo)
	if err != nil || len(pSum2.CreatedStages) != 0 || len(pSum2.SkippedStages) != 3 {
		t.Fatalf("expected idempotent placement seed skip: %+v err=%v", pSum2, err)
	}

	userID := uuid.New()

	// 1. Initial status prompts onboarding & allows starting (always FREE despite denyAllLevelAccess)
	st0, err := pSvc.GetStatus(ctx, userID)
	if err != nil || !st0.ShouldPromptOnboarding || !st0.CanStart || len(st0.AvailableStages) != 3 {
		t.Fatalf("initial status unexpected: %+v err=%v", st0, err)
	}

	// 2. Dismiss onboarding
	if _, err := pSvc.DismissOnboarding(ctx, userID); err != nil {
		t.Fatal(err)
	}
	st1, _ := pSvc.GetStatus(ctx, userID)
	if st1.ShouldPromptOnboarding || st1.OnboardingDismissedAt == nil {
		t.Fatalf("onboarding should be dismissed: %+v", st1)
	}

	// 3. Start attempt & abandon -> MUST NOT trigger 7-day cooldown!
	abandonedAtt, createdNew, err := pSvc.StartOrResumeAttempt(ctx, userID)
	if err != nil || !createdNew || abandonedAtt.CurrentStage != StageKana || abandonedAtt.ActiveStage == nil {
		t.Fatalf("start attempt failed: %+v err=%v", abandonedAtt, err)
	}
	if _, err := pSvc.AbandonAttempt(ctx, userID, abandonedAtt.AttemptID); err != nil {
		t.Fatalf("abandon failed: %v", err)
	}
	stAfterAbandon, _ := pSvc.GetStatus(ctx, userID)
	if !stAfterAbandon.CanStart || stAfterAbandon.CooldownRemainingSeconds != 0 {
		t.Fatalf("abandoned attempt must NOT trigger cooldown: %+v", stAfterAbandon)
	}

	// 4. Start real attempt: pass Kana (7/8 = 87.5% >= 70%), pass N5 (6/8 = 75% >= 70%), fail N4 (4/8 = 50% < 70%)
	att, createdNew, err := pSvc.StartOrResumeAttempt(ctx, userID)
	if err != nil || !createdNew || att.CurrentStage != StageKana {
		t.Fatalf("start real attempt failed: %+v err=%v", att, err)
	}
	// Verify ONLY placement questions were drawn
	for _, q := range att.ActiveStage.Questions {
		if jRepo.questions[q.QuestionID].Usage != UsagePlacement {
			t.Fatalf("mock question leaked into placement stage!")
		}
	}

	// Submit Kana: 7/8 correct -> passes and advances to N5
	kanaAns := make([]AnswerInput, len(att.ActiveStage.Questions))
	for i, q := range att.ActiveStage.Questions {
		correct := jRepo.questions[q.QuestionID].CorrectIndex
		sel := correct
		if i == 0 {
			sel = (correct + 1) % 4 // 1 wrong
		}
		kanaAns[i] = AnswerInput{QuestionID: q.QuestionID, SelectedIndex: sel}
	}
	subKana, err := pSvc.SubmitStage(ctx, userID, att.AttemptID, StageKana, SubmitPlacementStageRequest{Answers: kanaAns})
	if err != nil || !subKana.Passed || subKana.AttemptCompleted || subKana.NextStageCode == nil || *subKana.NextStageCode != StageN5 {
		t.Fatalf("kana submit should advance to N5: %+v err=%v", subKana, err)
	}

	// Submit N5: 6/8 correct (75% >= 70%) -> passes and advances to N4
	n5Ans := make([]AnswerInput, len(subKana.Attempt.ActiveStage.Questions))
	for i, q := range subKana.Attempt.ActiveStage.Questions {
		correct := jRepo.questions[q.QuestionID].CorrectIndex
		sel := correct
		if i < 2 {
			sel = (correct + 1) % int16(ExpectedOptionCount(q.MondaiType))
		}
		n5Ans[i] = AnswerInput{QuestionID: q.QuestionID, SelectedIndex: sel}
	}
	subN5, err := pSvc.SubmitStage(ctx, userID, att.AttemptID, StageN5, SubmitPlacementStageRequest{Answers: n5Ans})
	if err != nil || !subN5.Passed || subN5.AttemptCompleted || subN5.NextStageCode == nil || *subN5.NextStageCode != StageN4 {
		t.Fatalf("N5 submit should advance to N4: %+v err=%v", subN5, err)
	}

	// Submit N4: 4/8 correct (50% < 70%) -> fails N4 and completes attempt!
	n4Ans := make([]AnswerInput, len(subN5.Attempt.ActiveStage.Questions))
	for i, q := range subN5.Attempt.ActiveStage.Questions {
		correct := jRepo.questions[q.QuestionID].CorrectIndex
		sel := correct
		if i < 4 {
			sel = (correct + 1) % int16(ExpectedOptionCount(q.MondaiType))
		}
		n4Ans[i] = AnswerInput{QuestionID: q.QuestionID, SelectedIndex: sel}
	}
	subN4, err := pSvc.SubmitStage(ctx, userID, att.AttemptID, StageN4, SubmitPlacementStageRequest{Answers: n4Ans})
	if err != nil || subN4.Passed || !subN4.AttemptCompleted || subN4.Attempt.Result == nil {
		t.Fatalf("N4 fail should complete attempt with result: %+v err=%v", subN4, err)
	}
	res := subN4.Attempt.Result
	if res.CurrentLevel != "N5" || res.RecommendedLevel != "N4" || !res.IsRecommendationOnly || res.RecommendedCourse == nil || res.RecommendedCourse.LevelCode != "N4" {
		t.Fatalf("unexpected placement outcome: %+v", res)
	}
	for _, cta := range res.WeakModuleCTAs {
		if cta.Route == "/grammar" || cta.Route == "/reading" || cta.Route == "/listening" {
			t.Fatalf("invalid weak module route %q (expected /bunpou, /dokkai, /choukai)", cta.Route)
		}
	}

	// 5. Verify profile updated & 7-day cooldown enforced
	prof := pRepo.profiles[userID]
	if prof.PlacementLevel == nil || *prof.PlacementLevel != "N5" || prof.PlacementCompletedAt == nil {
		t.Fatalf("user profile placement_level not persisted: %+v", prof)
	}
	if _, _, err := pSvc.StartOrResumeAttempt(ctx, userID); !errors.Is(err, ErrPlacementCooldown) {
		t.Fatalf("expected ErrPlacementCooldown within 7 days, got %v", err)
	}

	// Advance 7 days + 1 second -> retake allowed!
	now = now.Add(PlacementCooldownDuration + time.Second)
	stLater, _ := pSvc.GetStatus(ctx, userID)
	if !stLater.CanStart || stLater.CooldownRemainingSeconds != 0 {
		t.Fatalf("expected cooldown expired after 7 days: %+v", stLater)
	}

	// 6. Verify Fase B integration: wrong placement answers (1 kana + 2 N5 + 4 N4 = 7) captured in mistake_items
	//    and non-kana answers (8 N5 + 8 N4 = 16) logged in mondai telemetry!
	counts, _ := mRepo.GetMistakeCounts(ctx, userID)
	if counts.Active != 7 {
		t.Fatalf("expected 7 placement mistakes captured into Fase B mistake_items, got %+v", counts)
	}
	if len(mRepo.logs) < 16 {
		t.Fatalf("expected >= 16 non-kana placement mondai telemetry logs, got %d", len(mRepo.logs))
	}
}

func TestPlacementHTTPZeroLeakageAndStrictJSON(t *testing.T) {
	jRepo := newMemRepo()
	pRepo := newMemPlacementRepo(jRepo)
	jSvc := &service{repo: jRepo, clock: time.Now}
	pSvc := &placementService{repo: pRepo, jlptRepo: jRepo, clock: time.Now}
	if _, err := SeedStarterPlacementPools(t.Context(), jSvc, pRepo); err != nil {
		t.Fatal(err)
	}

	userID := uuid.New()
	app := fiber.New()
	h := NewHandler(jSvc, stubMiddleware{userID: userID, role: "User"})
	h.RegisterPlacementRoutes(app, pSvc)

	// Start attempt -> raw JSON MUST NOT leak correct_index or explanation_html
	res, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v1/jlpt/placement/attempts", nil))
	if err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("POST placement attempts failed: status=%d err=%v", res.StatusCode, err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(res.Body)
	raw := buf.String()
	if strings.Contains(raw, "correct_index") || strings.Contains(raw, "explanation_html") || strings.Contains(raw, "audio_script") {
		t.Fatalf("SECURITY VIOLATION: placement stage leaked answer fields: %s", raw)
	}
	var env Envelope[PlacementAttemptDetail]
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatal(err)
	}

	// Unknown JSON field in stage submit returns 400
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/jlpt/placement/attempts/"+env.Data.AttemptID.String()+"/stages/kana/submit", strings.NewReader(`{"answers":[],"extra":1}`))
	badReq.Header.Set("Content-Type", "application/json")
	res, err = app.Test(badReq)
	if err != nil || res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown JSON field, got %d err=%v", res.StatusCode, err)
	}
}
