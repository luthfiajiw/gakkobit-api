package jlpt

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type denyAllLevelAccess struct{}

func (denyAllLevelAccess) CanAccessLevel(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return false, nil
}

type fakeTTS struct {
	enabled bool
	calls   []string
}

func (f *fakeTTS) Enabled() bool { return f.enabled }
func (f *fakeTTS) RenderSSML(_ context.Context, ssml string) ([]byte, error) {
	if !f.enabled {
		return nil, listening.ErrServiceUnavailable
	}
	f.calls = append(f.calls, ssml)
	return append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), []byte("fake-mp3-data")...), nil
}

type fakeStorage struct {
	enabled bool
	files   map[string][]byte
}

func (f *fakeStorage) Enabled() bool { return f.enabled }
func (f *fakeStorage) Upload(_ context.Context, bucket, path, _ string, body io.Reader) error {
	if f.files == nil {
		f.files = make(map[string][]byte)
	}
	b, _ := io.ReadAll(body)
	f.files[bucket+"/"+path] = b
	return nil
}
func (f *fakeStorage) PublicURL(bucket, path string) string {
	return "https://storage.test/" + bucket + "/" + path
}

type memRepo struct {
	levels       map[string]uuid.UUID
	media        map[uuid.UUID]MediaRef
	mediaByKey   map[string]MediaRef
	stimuli      map[uuid.UUID]StoredStimulusGroup
	questions    map[uuid.UUID]StoredQuestion
	packages     map[uuid.UUID]StoredPackage
	pkgSessions  map[uuid.UUID][]StoredPackageSession
	pkgQuestions map[uuid.UUID][]StoredPackageQuestion
	qToPkg       map[uuid.UUID]uuid.UUID
	attempts     map[uuid.UUID]StoredAttempt
	sessAttempts map[uuid.UUID][]StoredSessionAttempt
	answers      map[uuid.UUID]map[uuid.UUID]StoredAnswer
}

func newMemRepo() *memRepo {
	r := &memRepo{
		levels:       make(map[string]uuid.UUID),
		media:        make(map[uuid.UUID]MediaRef),
		mediaByKey:   make(map[string]MediaRef),
		stimuli:      make(map[uuid.UUID]StoredStimulusGroup),
		questions:    make(map[uuid.UUID]StoredQuestion),
		packages:     make(map[uuid.UUID]StoredPackage),
		pkgSessions:  make(map[uuid.UUID][]StoredPackageSession),
		pkgQuestions: make(map[uuid.UUID][]StoredPackageQuestion),
		qToPkg:       make(map[uuid.UUID]uuid.UUID),
		attempts:     make(map[uuid.UUID]StoredAttempt),
		sessAttempts: make(map[uuid.UUID][]StoredSessionAttempt),
		answers:      make(map[uuid.UUID]map[uuid.UUID]StoredAnswer),
	}
	for _, code := range CanonicalJLPTLevels {
		r.levels[code] = uuid.New()
	}
	return r
}

func (r *memRepo) UseTx(pgx.Tx) Repository { return r }

func (r *memRepo) GetLevelIDByCode(_ context.Context, code string) (uuid.UUID, error) {
	id, ok := r.levels[NormalizeLevelCode(code)]
	if !ok {
		return uuid.Nil, ErrNotFound
	}
	return id, nil
}

func (r *memRepo) InsertMedia(_ context.Context, ref MediaRef, _ uuid.UUID) (MediaRef, error) {
	if ref.ID == uuid.Nil {
		ref.ID = uuid.New()
	}
	r.media[ref.ID] = ref
	r.mediaByKey[ref.Bucket+"/"+ref.ObjectPath] = ref
	return ref, nil
}

func (r *memRepo) FindMediaByBucketPath(_ context.Context, bucket, objectPath string) (MediaRef, bool, error) {
	ref, ok := r.mediaByKey[bucket+"/"+objectPath]
	return ref, ok, nil
}

func (r *memRepo) GetMediaByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]MediaRef, error) {
	out := make(map[uuid.UUID]MediaRef, len(ids))
	for _, id := range ids {
		if m, ok := r.media[id]; ok {
			out[id] = m
		}
	}
	return out, nil
}

func (r *memRepo) ListStimulusGroups(_ context.Context, f StimulusGroupFilter) ([]StoredStimulusGroup, utils.PaginationMeta, error) {
	out := make([]StoredStimulusGroup, 0, len(r.stimuli))
	for _, g := range r.stimuli {
		out = append(out, g)
	}
	return out, utils.BuildPaginationMeta(f.Pagination, len(out)), nil
}

func (r *memRepo) GetStimulusGroup(_ context.Context, id uuid.UUID) (StoredStimulusGroup, error) {
	g, ok := r.stimuli[id]
	if !ok {
		return StoredStimulusGroup{}, ErrNotFound
	}
	return g, nil
}

func (r *memRepo) GetStimulusGroupsByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]StoredStimulusGroup, error) {
	out := make(map[uuid.UUID]StoredStimulusGroup)
	for _, id := range ids {
		if g, ok := r.stimuli[id]; ok {
			out[id] = g
		}
	}
	return out, nil
}

func (r *memRepo) CreateStimulusGroup(_ context.Context, g StoredStimulusGroup) (StoredStimulusGroup, error) {
	if g.ID == uuid.Nil {
		g.ID = uuid.New()
	}
	r.stimuli[g.ID] = g
	return g, nil
}

func (r *memRepo) UpdateStimulusGroup(_ context.Context, g StoredStimulusGroup) (StoredStimulusGroup, error) {
	if _, ok := r.stimuli[g.ID]; !ok {
		return StoredStimulusGroup{}, ErrNotFound
	}
	r.stimuli[g.ID] = g
	return g, nil
}

func (r *memRepo) UpdateStimulusGroupAudio(_ context.Context, id uuid.UUID, audioMediaID *uuid.UUID, scriptHash string) error {
	g, ok := r.stimuli[id]
	if !ok {
		return ErrNotFound
	}
	g.AudioMediaID = audioMediaID
	g.AudioScriptHash = scriptHash
	r.stimuli[id] = g
	return nil
}

func (r *memRepo) DeleteStimulusGroup(_ context.Context, id uuid.UUID) error {
	delete(r.stimuli, id)
	return nil
}

func (r *memRepo) hydrateQAssignment(q StoredQuestion) StoredQuestion {
	if pid, ok := r.qToPkg[q.ID]; ok {
		q.AssignedPackageID = &pid
		if p, pok := r.packages[pid]; pok {
			q.AssignedPackageTitle = p.Title
		}
	}
	return q
}

func (r *memRepo) ListQuestions(_ context.Context, f QuestionFilter) ([]StoredQuestion, utils.PaginationMeta, error) {
	out := make([]StoredQuestion, 0)
	for _, q := range r.questions {
		q = r.hydrateQAssignment(q)
		if f.UnassignedMock && (q.Usage != UsageMock || q.AssignedPackageID != nil) {
			continue
		}
		out = append(out, q)
	}
	return out, utils.BuildPaginationMeta(f.Pagination, len(out)), nil
}

func (r *memRepo) GetQuestion(_ context.Context, id uuid.UUID) (StoredQuestion, error) {
	q, ok := r.questions[id]
	if !ok {
		return StoredQuestion{}, ErrNotFound
	}
	return r.hydrateQAssignment(q), nil
}

func (r *memRepo) GetQuestionsByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]StoredQuestion, error) {
	out := make(map[uuid.UUID]StoredQuestion)
	for _, id := range ids {
		if q, ok := r.questions[id]; ok {
			out[id] = r.hydrateQAssignment(q)
		}
	}
	return out, nil
}

func (r *memRepo) CreateQuestion(_ context.Context, q StoredQuestion) (StoredQuestion, error) {
	if q.ID == uuid.Nil {
		q.ID = uuid.New()
	}
	q.Version = 1
	r.questions[q.ID] = q
	return q, nil
}

func (r *memRepo) UpdateQuestion(_ context.Context, q StoredQuestion, expectedVersion int) (StoredQuestion, error) {
	cur, ok := r.questions[q.ID]
	if !ok {
		return StoredQuestion{}, ErrNotFound
	}
	if expectedVersion != 0 && cur.Version != expectedVersion {
		return StoredQuestion{}, ErrConflict
	}
	q.Version = cur.Version + 1
	r.questions[q.ID] = q
	return q, nil
}

func (r *memRepo) UpdateQuestionAudio(_ context.Context, id uuid.UUID, audioMediaID *uuid.UUID, scriptHash string, options []StoredOption) error {
	q, ok := r.questions[id]
	if !ok {
		return ErrNotFound
	}
	q.AudioMediaID = audioMediaID
	q.AudioScriptHash = scriptHash
	q.Options = options
	r.questions[id] = q
	return nil
}

func (r *memRepo) DeleteQuestion(_ context.Context, id uuid.UUID) error {
	if _, assigned := r.qToPkg[id]; assigned {
		return ErrConflict
	}
	delete(r.questions, id)
	return nil
}

func (r *memRepo) ListAdminPackages(_ context.Context, f PackageFilter) ([]AdminPackageSummary, utils.PaginationMeta, error) {
	out := make([]AdminPackageSummary, 0, len(r.packages))
	for _, p := range r.packages {
		out = append(out, AdminPackageSummary{
			ID: p.ID, Code: p.Code, Title: p.Title, Level: p.LevelCode,
			OrderIndex: p.OrderIndex, IsFreeTeaser: p.IsFreeTeaser, IsPublished: p.IsPublished,
			TotalQuestions: len(r.pkgQuestions[p.ID]), Version: p.Version,
		})
	}
	return out, utils.BuildPaginationMeta(f.Pagination, len(out)), nil
}

func (r *memRepo) GetPackage(_ context.Context, id uuid.UUID) (StoredPackage, error) {
	p, ok := r.packages[id]
	if !ok {
		return StoredPackage{}, ErrNotFound
	}
	return p, nil
}

func (r *memRepo) GetPackageByCode(_ context.Context, code string) (StoredPackage, bool, error) {
	for _, p := range r.packages {
		if p.Code == code {
			return p, true, nil
		}
	}
	return StoredPackage{}, false, nil
}

func (r *memRepo) GetPackageSessions(_ context.Context, packageID uuid.UUID) ([]StoredPackageSession, error) {
	return r.pkgSessions[packageID], nil
}

func (r *memRepo) GetPackageQuestions(_ context.Context, packageID uuid.UUID) ([]StoredPackageQuestion, error) {
	list := r.pkgQuestions[packageID]
	out := make([]StoredPackageQuestion, len(list))
	for i, pq := range list {
		pq.Question = r.hydrateQAssignment(r.questions[pq.QuestionID])
		out[i] = pq
	}
	return out, nil
}

func (r *memRepo) GetSessionQuestions(_ context.Context, packageSessionID uuid.UUID) ([]StoredPackageQuestion, error) {
	out := make([]StoredPackageQuestion, 0)
	for _, list := range r.pkgQuestions {
		for _, pq := range list {
			if pq.PackageSessionID == packageSessionID {
				pq.Question = r.hydrateQAssignment(r.questions[pq.QuestionID])
				out = append(out, pq)
			}
		}
	}
	return out, nil
}

func (r *memRepo) CreatePackage(_ context.Context, pkg StoredPackage, sessions []StoredPackageSession) (StoredPackage, error) {
	if pkg.ID == uuid.Nil {
		pkg.ID = uuid.New()
	}
	pkg.Version = 1
	r.packages[pkg.ID] = pkg
	for i := range sessions {
		if sessions[i].ID == uuid.Nil {
			sessions[i].ID = uuid.New()
		}
		sessions[i].PackageID = pkg.ID
	}
	r.pkgSessions[pkg.ID] = sessions
	return pkg, nil
}

func (r *memRepo) UpdatePackage(_ context.Context, pkg StoredPackage, expectedVersion int) (StoredPackage, error) {
	cur, ok := r.packages[pkg.ID]
	if !ok {
		return StoredPackage{}, ErrNotFound
	}
	if expectedVersion != 0 && cur.Version != expectedVersion {
		return StoredPackage{}, ErrConflict
	}
	pkg.Version = cur.Version + 1
	r.packages[pkg.ID] = pkg
	return pkg, nil
}

func (r *memRepo) ReplacePackageQuestions(_ context.Context, packageID uuid.UUID, assignments []StoredPackageQuestion) error {
	for qid, pid := range r.qToPkg {
		if pid == packageID {
			delete(r.qToPkg, qid)
		}
	}
	for _, a := range assignments {
		if existingPkg, exists := r.qToPkg[a.QuestionID]; exists && existingPkg != packageID {
			return ErrConflict
		}
		r.qToPkg[a.QuestionID] = packageID
	}
	r.pkgQuestions[packageID] = assignments
	return nil
}

func (r *memRepo) SetPackagePublished(_ context.Context, packageID uuid.UUID, published bool) (StoredPackage, error) {
	p, ok := r.packages[packageID]
	if !ok {
		return StoredPackage{}, ErrNotFound
	}
	p.IsPublished = published
	p.Version++
	r.packages[packageID] = p
	return p, nil
}

func (r *memRepo) DeletePackage(_ context.Context, packageID uuid.UUID) error {
	delete(r.packages, packageID)
	return nil
}

func (r *memRepo) ListPublishedPackages(_ context.Context, _ uuid.UUID, f PackageFilter) ([]StudentPackageSummary, utils.PaginationMeta, error) {
	out := make([]StudentPackageSummary, 0)
	for _, p := range r.packages {
		if !p.IsPublished {
			continue
		}
		out = append(out, StudentPackageSummary{
			ID:           p.ID,
			Code:         p.Code,
			Title:        p.Title,
			Level:        p.LevelCode,
			OrderIndex:   p.OrderIndex,
			IsFree:       p.IsFreeTeaser || p.OrderIndex == 0,
			levelID:      p.LevelID,
			isFreeTeaser: p.IsFreeTeaser,
		})
	}
	return out, utils.BuildPaginationMeta(f.Pagination, len(out)), nil
}

func (r *memRepo) ListUserPackageAttempts(_ context.Context, userID, packageID uuid.UUID) ([]StudentAttemptHistoryItem, error) {
	out := make([]StudentAttemptHistoryItem, 0)
	for _, a := range r.attempts {
		if a.UserID == userID && a.PackageID == packageID {
			out = append(out, StudentAttemptHistoryItem{
				AttemptID: a.ID, AttemptNumber: a.AttemptNumber, IsFirstAttempt: a.IsFirstAttempt,
				Status: a.Status, EstimatedTotalScore: a.EstimatedTotalScore, EstimatedPassed: a.EstimatedPassed,
				StartedAt: a.StartedAt, SubmittedAt: a.SubmittedAt, ResumeUntil: a.ResumeUntil,
			})
		}
	}
	return out, nil
}

func (r *memRepo) GetInProgressAttempt(_ context.Context, userID, packageID uuid.UUID) (StoredAttempt, bool, error) {
	for _, a := range r.attempts {
		if a.UserID == userID && a.PackageID == packageID && a.Status == AttemptStatusInProgress {
			return a, true, nil
		}
	}
	return StoredAttempt{}, false, nil
}

func (r *memRepo) GetNextAttemptNumber(_ context.Context, userID, packageID uuid.UUID) (int, error) {
	maxNum := 0
	for _, a := range r.attempts {
		if a.UserID == userID && a.PackageID == packageID && a.AttemptNumber > maxNum {
			maxNum = a.AttemptNumber
		}
	}
	return maxNum + 1, nil
}

func (r *memRepo) CreateAttempt(_ context.Context, att StoredAttempt, sessions []StoredSessionAttempt) (StoredAttempt, error) {
	r.attempts[att.ID] = att
	cp := make([]StoredSessionAttempt, len(sessions))
	copy(cp, sessions)
	r.sessAttempts[att.ID] = cp
	r.answers[att.ID] = make(map[uuid.UUID]StoredAnswer)
	return att, nil
}

func (r *memRepo) GetAttempt(_ context.Context, attemptID, userID uuid.UUID) (StoredAttempt, error) {
	a, ok := r.attempts[attemptID]
	if !ok || a.UserID != userID {
		return StoredAttempt{}, ErrNotFound
	}
	return a, nil
}

func (r *memRepo) GetAttemptSessions(_ context.Context, attemptID uuid.UUID) ([]StoredSessionAttempt, error) {
	list := r.sessAttempts[attemptID]
	out := make([]StoredSessionAttempt, len(list))
	for i, sa := range list {
		cnt := 0
		for _, ans := range r.answers[attemptID] {
			if ans.SessionAttemptID == sa.ID {
				cnt++
			}
		}
		sa.AnsweredCount = cnt
		out[i] = sa
	}
	return out, nil
}

func (r *memRepo) StartSessionAttempt(_ context.Context, sessionAttemptID uuid.UUID, startedAt, expiresAt time.Time) error {
	for aid, list := range r.sessAttempts {
		for i := range list {
			if list[i].ID == sessionAttemptID {
				if list[i].Status != SessionStatusNotStarted {
					return ErrSessionLocked
				}
				list[i].Status = SessionStatusInProgress
				list[i].StartedAt = &startedAt
				list[i].ExpiresAt = &expiresAt
				r.sessAttempts[aid] = list
				return nil
			}
		}
	}
	return ErrNotFound
}

func (r *memRepo) CloseSessionAttempt(_ context.Context, sessionAttemptID uuid.UUID, status SessionAttemptStatus, submittedAt time.Time) error {
	for aid, list := range r.sessAttempts {
		for i := range list {
			if list[i].ID == sessionAttemptID {
				list[i].Status = status
				list[i].SubmittedAt = &submittedAt
				r.sessAttempts[aid] = list
				return nil
			}
		}
	}
	return ErrNotFound
}

func (r *memRepo) UpsertAnswer(_ context.Context, ans StoredAnswer) error {
	if r.answers[ans.AttemptID] == nil {
		r.answers[ans.AttemptID] = make(map[uuid.UUID]StoredAnswer)
	}
	r.answers[ans.AttemptID][ans.QuestionID] = ans
	return nil
}

func (r *memRepo) GetAttemptAnswers(_ context.Context, attemptID uuid.UUID) (map[uuid.UUID]StoredAnswer, error) {
	out := make(map[uuid.UUID]StoredAnswer)
	for k, v := range r.answers[attemptID] {
		out[k] = v
	}
	return out, nil
}

func (r *memRepo) FinalizeAttempt(_ context.Context, attemptID uuid.UUID, status AttemptStatus, submittedAt time.Time, totalQuestions, correctCount, estimatedTotal int, estimatedPassed bool, sectionScores []ScoredSectionResult) error {
	a, ok := r.attempts[attemptID]
	if !ok {
		return ErrNotFound
	}
	a.Status = status
	a.SubmittedAt = &submittedAt
	a.TotalQuestions = totalQuestions
	a.CorrectCount = correctCount
	a.EstimatedTotalScore = estimatedTotal
	a.EstimatedPassed = estimatedPassed
	a.SectionScores = sectionScores
	r.attempts[attemptID] = a
	return nil
}

// --- Tests ---

func TestStarterSeederIdempotencyAndStrictExamFlow(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo()
	now := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	svc := &service{
		repo:        repo,
		levelAccess: denyAllLevelAccess{}, // Student has NO paid access
		tts:         &fakeTTS{enabled: true},
		storage:     &fakeStorage{enabled: true},
		audioBucket: "choukai-audio",
		imageBucket: "choukai-images",
		clock:       func() time.Time { return now },
	}

	// 1. Seed starter N5 #1 and N4 #1
	sum1, err := SeedStarterPackages(ctx, svc, repo)
	if err != nil {
		t.Fatalf("SeedStarterPackages failed: %v", err)
	}
	if len(sum1.CreatedPackages) != 2 || len(sum1.SkippedPackages) != 0 {
		t.Fatalf("expected 2 created, got %+v", sum1)
	}
	// Idempotent second run
	sum2, err := SeedStarterPackages(ctx, svc, repo)
	if err != nil || len(sum2.CreatedPackages) != 0 || len(sum2.SkippedPackages) != 2 {
		t.Fatalf("expected idempotent skip, got %+v err=%v", sum2, err)
	}

	n5Pkg, ok, _ := repo.GetPackageByCode(ctx, "n5-mock-1")
	if !ok || !n5Pkg.IsPublished || !n5Pkg.IsFreeTeaser {
		t.Fatalf("n5-mock-1 not seeded properly: %+v", n5Pkg)
	}

	// 2. Free teaser Paket #1 is accessible even when LevelAccessChecker denies!
	studentID := uuid.New()
	att, createdNew, err := svc.StartOrResumeAttempt(ctx, studentID, n5Pkg.ID)
	if err != nil || !createdNew || !att.IsFirstAttempt || att.AttemptNumber != 1 {
		t.Fatalf("StartOrResumeAttempt failed: att=%+v new=%v err=%v", att, createdNew, err)
	}
	if len(att.Sessions) != 3 {
		t.Fatalf("expected 3 timed sessions for N5, got %d", len(att.Sessions))
	}

	// 3. Cannot skip ahead to Session 2 before Session 1 is completed
	if _, err := svc.StartSession(ctx, studentID, att.AttemptID, att.Sessions[1].SessionAttemptID); !errors.Is(err, ErrPreviousSessionIncomplete) {
		t.Fatalf("expected ErrPreviousSessionIncomplete, got %v", err)
	}

	// 4. Start Session 1 (Moji-Goi, 20 min)
	s1, err := svc.StartSession(ctx, studentID, att.AttemptID, att.Sessions[0].SessionAttemptID)
	if err != nil || len(s1.Questions) == 0 || s1.IsChoukai {
		t.Fatalf("StartSession(1) failed: %+v err=%v", s1, err)
	}
	if !s1.ExpiresAt.Equal(now.Add(20 * time.Minute)) {
		t.Fatalf("unexpected expires_at: %v", s1.ExpiresAt)
	}

	// Zero answer leakage check while in_progress
	inProgDetail, err := svc.GetAttemptDetail(ctx, studentID, att.AttemptID)
	if err != nil || inProgDetail.Result != nil || len(inProgDetail.ReviewSessions) != 0 || inProgDetail.ActiveSession == nil {
		t.Fatalf("in-progress detail leaked results or missing active session: %+v err=%v", inProgDetail, err)
	}

	// Answer all Session 1 questions correctly and submit
	s1Ans := make([]AnswerInput, 0, len(s1.Questions))
	for _, q := range s1.Questions {
		stored := repo.questions[q.QuestionID]
		s1Ans = append(s1Ans, AnswerInput{QuestionID: q.QuestionID, SelectedIndex: stored.CorrectIndex})
	}
	if _, err := svc.SaveSessionAnswers(ctx, studentID, att.AttemptID, att.Sessions[0].SessionAttemptID, SaveAnswersRequest{Answers: s1Ans}); err != nil {
		t.Fatalf("SaveSessionAnswers failed: %v", err)
	}
	sub1, err := svc.SubmitSession(ctx, studentID, att.AttemptID, att.Sessions[0].SessionAttemptID, SaveAnswersRequest{})
	if err != nil || sub1.AttemptCompleted {
		t.Fatalf("SubmitSession(1) unexpected: completed=%v err=%v", sub1.AttemptCompleted, err)
	}

	// 5. Cannot revisit Session 1 after submit
	if _, err := svc.StartSession(ctx, studentID, att.AttemptID, att.Sessions[0].SessionAttemptID); !errors.Is(err, ErrSessionLocked) {
		t.Fatalf("expected ErrSessionLocked on revisit, got %v", err)
	}

	// 6. Take a 2-hour break between sessions (within 24h resume window) -> resume works
	now = now.Add(2 * time.Hour)
	resumed, createdNew2, err := svc.StartOrResumeAttempt(ctx, studentID, n5Pkg.ID)
	if err != nil || createdNew2 || resumed.AttemptID != att.AttemptID {
		t.Fatalf("expected resume of same attempt, got new=%v id=%v err=%v", createdNew2, resumed.AttemptID, err)
	}

	// Start & submit Session 2 (Bunpou-Dokkai)
	s2, err := svc.StartSession(ctx, studentID, att.AttemptID, att.Sessions[1].SessionAttemptID)
	if err != nil || len(s2.Questions) == 0 {
		t.Fatalf("StartSession(2) failed: %v", err)
	}
	s2Ans := make([]AnswerInput, 0, len(s2.Questions))
	for _, q := range s2.Questions {
		s2Ans = append(s2Ans, AnswerInput{QuestionID: q.QuestionID, SelectedIndex: repo.questions[q.QuestionID].CorrectIndex})
	}
	if _, err := svc.SubmitSession(ctx, studentID, att.AttemptID, att.Sessions[1].SessionAttemptID, SaveAnswersRequest{Answers: s2Ans}); err != nil {
		t.Fatalf("SubmitSession(2) failed: %v", err)
	}

	// Start & submit Session 3 (Choukai)
	s3, err := svc.StartSession(ctx, studentID, att.AttemptID, att.Sessions[2].SessionAttemptID)
	if err != nil || !s3.IsChoukai || len(s3.Questions) == 0 {
		t.Fatalf("StartSession(3) failed: isChoukai=%v err=%v", s3.IsChoukai, err)
	}
	s3Ans := make([]AnswerInput, 0, len(s3.Questions))
	for _, q := range s3.Questions {
		s3Ans = append(s3Ans, AnswerInput{QuestionID: q.QuestionID, SelectedIndex: repo.questions[q.QuestionID].CorrectIndex})
	}
	sub3, err := svc.SubmitSession(ctx, studentID, att.AttemptID, att.Sessions[2].SessionAttemptID, SaveAnswersRequest{Answers: s3Ans})
	if err != nil || !sub3.AttemptCompleted || sub3.Result == nil {
		t.Fatalf("SubmitSession(3) should complete attempt: %+v err=%v", sub3, err)
	}
	if sub3.Result.EstimatedTotalScore != 180 || !sub3.Result.EstimatedPassed || !sub3.Result.IsEstimate || !sub3.Result.IsFirstAttempt {
		t.Fatalf("unexpected perfect score result: %+v", sub3.Result)
	}

	// 7. Post-submit review exposes explanations & correct answers
	completedDetail, err := svc.GetAttemptDetail(ctx, studentID, att.AttemptID)
	if err != nil || completedDetail.Result == nil || len(completedDetail.ReviewSessions) != 3 {
		t.Fatalf("expected full review after submit: %+v err=%v", completedDetail, err)
	}
	if completedDetail.ReviewSessions[0].Questions[0].ExplanationHTML == "" {
		t.Fatalf("expected explanation_html in post-submit review")
	}

	// 8. Unlimited retake -> attempt #2 has is_first_attempt = false
	att2, createdNew3, err := svc.StartOrResumeAttempt(ctx, studentID, n5Pkg.ID)
	if err != nil || !createdNew3 || att2.AttemptNumber != 2 || att2.IsFirstAttempt {
		t.Fatalf("expected retake attempt #2 with is_first_attempt=false: %+v err=%v", att2, err)
	}
}

func TestStrictTimerExpiryAnd24HourResumeExpiry(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo()
	now := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	svc := &service{
		repo:        repo,
		levelAccess: AllowAllLevelAccess{},
		clock:       func() time.Time { return now },
	}
	_, _ = SeedStarterPackages(ctx, svc, repo)
	n5Pkg, _, _ := repo.GetPackageByCode(ctx, "n5-mock-1")
	studentID := uuid.New()

	att, _, err := svc.StartOrResumeAttempt(ctx, studentID, n5Pkg.ID)
	if err != nil {
		t.Fatal(err)
	}
	s1, err := svc.StartSession(ctx, studentID, att.AttemptID, att.Sessions[0].SessionAttemptID)
	if err != nil {
		t.Fatal(err)
	}

	// Advance past Session 1 20m timer -> saving answers MUST return ErrSessionExpired
	now = now.Add(21 * time.Minute)
	_, err = svc.SaveSessionAnswers(ctx, studentID, att.AttemptID, att.Sessions[0].SessionAttemptID, SaveAnswersRequest{
		Answers: []AnswerInput{{QuestionID: s1.Questions[0].QuestionID, SelectedIndex: 0}},
	})
	if !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired after 21m, got %v", err)
	}

	// Advance past 24h resume window -> starting Session 2 MUST return ErrAttemptExpired
	now = now.Add(24 * time.Hour)
	_, err = svc.StartSession(ctx, studentID, att.AttemptID, att.Sessions[1].SessionAttemptID)
	if !errors.Is(err, ErrAttemptExpired) {
		t.Fatalf("expected ErrAttemptExpired after 24h, got %v", err)
	}
}

func TestPaidPackageGatingAndQuestionExclusivity(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo()
	svc := &service{
		repo:        repo,
		levelAccess: denyAllLevelAccess{},
		clock:       time.Now,
	}

	// Create 1 placement question and 1 mock question
	placementQ, err := svc.CreateQuestion(ctx, QuestionInput{
		Level:      "N5",
		Section:    SectionMojiGoi,
		MondaiType: MondaiKanjiYomi,
		Usage:      UsagePlacement,
		PromptText: "Placement Q",
		Options:    []QuestionOptionInput{{Label: "a"}, {Label: "b"}, {Label: "c"}, {Label: "d"}},
	})
	if err != nil {
		t.Fatalf("create placement Q: %v", err)
	}
	mockQ, err := svc.CreateQuestion(ctx, QuestionInput{
		Level:      "N5",
		Section:    SectionMojiGoi,
		MondaiType: MondaiKanjiYomi,
		Usage:      UsageMock,
		PromptText: "Mock Q",
		Options:    []QuestionOptionInput{{Label: "a"}, {Label: "b"}, {Label: "c"}, {Label: "d"}},
	})
	if err != nil {
		t.Fatalf("create mock Q: %v", err)
	}

	pkg1, err := svc.CreatePackage(ctx, CreatePackageInput{Level: "N5", Code: "n5-pkg-1", Title: "N5 #1", OrderIndex: 0, IsFreeTeaser: true})
	if err != nil {
		t.Fatal(err)
	}
	pkg2, err := svc.CreatePackage(ctx, CreatePackageInput{Level: "N5", Code: "n5-pkg-2", Title: "N5 #2", OrderIndex: 1, IsFreeTeaser: false})
	if err != nil {
		t.Fatal(err)
	}

	// Placement question CANNOT be assigned to a mock package
	_, err = svc.UpdatePackage(ctx, pkg1.ID, UpdatePackageInput{
		Title: pkg1.Title, OrderIndex: 0, IsFreeTeaser: true, Version: pkg1.Version,
		Sessions: []PackageSessionUpdateInput{
			{SessionCode: TimedSessionMojiGoi, Questions: []PackageSessionQuestionInput{{QuestionID: placementQ.ID}}},
		},
	})
	if err == nil {
		t.Fatalf("expected error when assigning placement question to mock package")
	}

	// Assign mockQ to pkg1 succeeds
	_, err = svc.UpdatePackage(ctx, pkg1.ID, UpdatePackageInput{
		Title: pkg1.Title, OrderIndex: 0, IsFreeTeaser: true, Version: pkg1.Version,
		Sessions: []PackageSessionUpdateInput{
			{SessionCode: TimedSessionMojiGoi, Questions: []PackageSessionQuestionInput{{QuestionID: mockQ.ID}}},
		},
	})
	if err != nil {
		t.Fatalf("assign mockQ to pkg1 failed: %v", err)
	}

	// Assigning same mockQ to pkg2 MUST fail with ErrConflict
	_, err = svc.UpdatePackage(ctx, pkg2.ID, UpdatePackageInput{
		Title: pkg2.Title, OrderIndex: 1, IsFreeTeaser: false, Version: pkg2.Version,
		Sessions: []PackageSessionUpdateInput{
			{SessionCode: TimedSessionMojiGoi, Questions: []PackageSessionQuestionInput{{QuestionID: mockQ.ID}}},
		},
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict for duplicate mock question assignment, got %v", err)
	}

	// Changing mockQ usage to placement while assigned MUST fail with ErrConflict
	_, err = svc.UpdateQuestion(ctx, mockQ.ID, QuestionInput{
		Level: "N5", Section: SectionMojiGoi, MondaiType: MondaiKanjiYomi, Usage: UsagePlacement,
		PromptText: "Mock Q", Options: []QuestionOptionInput{{Label: "a"}, {Label: "b"}, {Label: "c"}, {Label: "d"}},
		Version: mockQ.Version,
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict when mutating assigned question usage, got %v", err)
	}

	// Changing mockQ section while assigned MUST also fail with ErrConflict
	_, err = svc.UpdateQuestion(ctx, mockQ.ID, QuestionInput{
		Level: "N5", Section: SectionBunpou, MondaiType: MondaiBunpouKeishiki, Usage: UsageMock,
		PromptText: "Mock Q", Options: []QuestionOptionInput{{Label: "a"}, {Label: "b"}, {Label: "c"}, {Label: "d"}},
		Version: mockQ.Version,
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict when mutating assigned question section, got %v", err)
	}

	// Publish guard: Choukai question without audio or script MUST block publishing
	bunpouQ, err := svc.CreateQuestion(ctx, QuestionInput{
		Level: "N5", Section: SectionBunpou, MondaiType: MondaiBunpouKeishiki, Usage: UsageMock,
		PromptText: "Bunpou Q", Options: []QuestionOptionInput{{Label: "a"}, {Label: "b"}, {Label: "c"}, {Label: "d"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	choukaiNoAudioQ, err := svc.CreateQuestion(ctx, QuestionInput{
		Level: "N5", Section: SectionChoukai, MondaiType: MondaiKadaiRikai, Usage: UsageMock,
		PromptText: "Choukai without audio", Options: []QuestionOptionInput{{Label: "a"}, {Label: "b"}, {Label: "c"}, {Label: "d"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pkg1Fresh, _ := svc.GetAdminPackage(ctx, pkg1.ID)
	_, err = svc.UpdatePackage(ctx, pkg1.ID, UpdatePackageInput{
		Title: pkg1.Title, OrderIndex: 0, IsFreeTeaser: true, Version: pkg1Fresh.Version,
		Sessions: []PackageSessionUpdateInput{
			{SessionCode: TimedSessionMojiGoi, Questions: []PackageSessionQuestionInput{{QuestionID: mockQ.ID}}},
			{SessionCode: TimedSessionBunpouDokkai, Questions: []PackageSessionQuestionInput{{QuestionID: bunpouQ.ID}}},
			{SessionCode: TimedSessionChoukai, Questions: []PackageSessionQuestionInput{{QuestionID: choukaiNoAudioQ.ID}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var ferrs FieldErrors
	if _, err := svc.PublishPackage(ctx, pkg1.ID, true); !errors.As(err, &ferrs) {
		t.Fatalf("expected validation error publishing package with silent Choukai question, got %v", err)
	}

	// Publish pkg2 (force published in repo) -> paid package MUST reject student without level access
	_, _ = repo.SetPackagePublished(ctx, pkg2.ID, true)
	_, _, err = svc.StartOrResumeAttempt(ctx, uuid.New(), pkg2.ID)
	if !errors.Is(err, ErrLevelAccessRequired) {
		t.Fatalf("expected ErrLevelAccessRequired for paid package #2, got %v", err)
	}
}

func TestAudioTTSHashCacheAndManualMP3Upload(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo()
	tts := &fakeTTS{enabled: true}
	storage := &fakeStorage{enabled: true}
	svc := &service{
		repo:        repo,
		tts:         tts,
		storage:     storage,
		audioBucket: "choukai-audio",
		imageBucket: "choukai-images",
		clock:       time.Now,
	}

	adminID := uuid.New()
	q, err := svc.CreateQuestion(ctx, QuestionInput{
		Level:      "N5",
		Section:    SectionChoukai,
		MondaiType: MondaiSokujiOutou,
		Usage:      UsageMock,
		PromptText: "Sokuji test",
		AudioScript: []listening.ScriptTurn{
			{Speaker: "A", Voice: "ja-JP-NanamiNeural", Text: "ありがとう。"},
		},
		Options: []QuestionOptionInput{
			{Label: "1", ScriptText: "どういたしまして。", Voice: "ja-JP-KeitaNeural"},
			{Label: "2", ScriptText: "さようなら。", Voice: "ja-JP-KeitaNeural"},
			{Label: "3", ScriptText: "おはようございます。", Voice: "ja-JP-KeitaNeural"},
		},
		CorrectIndex: 0,
	})
	if err != nil {
		t.Fatalf("CreateQuestion sokuji failed: %v", err)
	}

	// First render -> 4 TTS calls (1 main + 3 options)
	res1, err := svc.RenderQuestionAudio(ctx, adminID, q.ID)
	if err != nil || res1.RenderedCount != 4 || res1.CachedCount != 0 || len(tts.calls) != 4 {
		t.Fatalf("first render unexpected: %+v calls=%d err=%v", res1, len(tts.calls), err)
	}

	// Second render with identical script -> 100% cache hit, 0 new TTS calls
	res2, err := svc.RenderQuestionAudio(ctx, adminID, q.ID)
	if err != nil || res2.RenderedCount != 0 || res2.CachedCount != 4 || len(tts.calls) != 4 {
		t.Fatalf("second render should hit hash cache: %+v calls=%d err=%v", res2, len(tts.calls), err)
	}

	// Manual MP3 upload
	mp3Bytes := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), bytes.Repeat([]byte{0xFF, 0xFB}, 16)...)
	media, err := svc.UploadMedia(ctx, adminID, "audio", "custom.mp3", "audio/mpeg", bytes.NewReader(mp3Bytes))
	if err != nil || media.Kind != "audio" || !strings.HasSuffix(media.URL, ".mp3") {
		t.Fatalf("manual MP3 upload failed: %+v err=%v", media, err)
	}

	// Reject non-MP3 bytes
	if _, err := svc.UploadMedia(ctx, adminID, "audio", "fake.mp3", "audio/mpeg", strings.NewReader("not-an-mp3")); err == nil {
		t.Fatalf("expected invalid MP3 header to fail validation")
	}
}
