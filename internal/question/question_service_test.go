package question

import (
	"context"
	"errors"
	"testing"

	"nihon-no-hikari-api/internal/activity"

	"github.com/google/uuid"
)

type serviceRepositoryStub struct {
	ContentRepository
	detail              *QuestionSetDetail
	startAttemptResult  *Attempt
	submitAttemptResult *AttemptResult
	abandonErr          error
	abandonCalled       bool
	abandonedAttemptID  uuid.UUID
	abandonedUserID     uuid.UUID
}

func (r *serviceRepositoryStub) ListQuestionSets(context.Context, uuid.UUID, uuid.UUID) ([]QuestionSet, error) {
	return nil, nil
}

func (r *serviceRepositoryStub) ListModuleExams(context.Context, uuid.UUID, uuid.UUID) ([]QuestionSet, error) {
	return nil, nil
}

func (r *serviceRepositoryStub) GetQuestionSetDetail(context.Context, uuid.UUID, uuid.UUID) (*QuestionSetDetail, error) {
	return r.detail, nil
}

func (r *serviceRepositoryStub) StartAttempt(context.Context, uuid.UUID, uuid.UUID) (*Attempt, error) {
	return r.startAttemptResult, nil
}

func (r *serviceRepositoryStub) AbandonAttempt(_ context.Context, _, attemptID, userID uuid.UUID) error {
	r.abandonCalled = true
	r.abandonedAttemptID = attemptID
	r.abandonedUserID = userID
	return r.abandonErr
}

func (r *serviceRepositoryStub) SubmitAttempt(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, SubmitAttemptRequest) (*AttemptResult, error) {
	return r.submitAttemptResult, nil
}

func TestGetQuestionSetDetail(t *testing.T) {
	questionSetID := uuid.New()
	questionID := uuid.New()
	optionID := uuid.New()
	repository := &serviceRepositoryStub{
		detail: &QuestionSetDetail{
			QuestionSet: QuestionSet{ID: questionSetID, Title: "Latihan membaca"},
			Questions: []Question{{
				ID:    questionID,
				Skill: SkillReading,
				Options: []QuestionOption{{
					ID:    optionID,
					Label: "a",
				}},
			}},
		},
	}
	service := NewService(nil, repository)

	response, err := service.GetQuestionSetDetail(context.Background(), questionSetID, uuid.New())
	if err != nil {
		t.Fatalf("GetQuestionSetDetail() error = %v", err)
	}
	if response.Data.ID != questionSetID || len(response.Data.Questions) != 1 {
		t.Fatalf("GetQuestionSetDetail() data = %#v", response.Data)
	}
	if len(response.Data.Questions[0].Options) != 1 || response.Data.Questions[0].Options[0].ID != optionID {
		t.Fatalf("GetQuestionSetDetail() options = %#v", response.Data.Questions[0].Options)
	}
}

func TestAbandonAttempt(t *testing.T) {
	repository := &serviceRepositoryStub{}
	service := NewService(nil, repository)
	attemptID := uuid.New()
	userID := uuid.New()

	response, err := service.AbandonAttempt(context.Background(), uuid.New(), attemptID, userID)
	if err != nil {
		t.Fatalf("AbandonAttempt() error = %v", err)
	}
	if !repository.abandonCalled || repository.abandonedAttemptID != attemptID || repository.abandonedUserID != userID {
		t.Fatal("AbandonAttempt() did not forward the attempt and user IDs")
	}
	if !response.Success || response.Message != "attempt berhasil ditinggalkan" {
		t.Fatalf("AbandonAttempt() response = %#v", response)
	}
}

func TestStartAttempt(t *testing.T) {
	questionSetID := uuid.New()
	attemptID := uuid.New()
	userID := uuid.New()
	trueVal := true
	explanation := "Penjelasan kata"

	stubAttempt := &Attempt{
		ID: attemptID,
		QuestionSet: QuestionSet{
			ID:   questionSetID,
			Kind: QuestionSetKindPractice,
		},
		Questions: []Question{
			{
				ID:          uuid.New(),
				Explanation: &explanation,
				Options: []QuestionOption{
					{
						ID:        uuid.New(),
						Label:     "A",
						IsCorrect: &trueVal,
					},
				},
			},
		},
	}

	repo := &serviceRepositoryStub{startAttemptResult: stubAttempt}
	svc := NewService(nil, repo)

	resp, err := svc.StartAttempt(context.Background(), questionSetID, userID)
	if err != nil {
		t.Fatalf("StartAttempt() error = %v", err)
	}
	if !resp.Success || resp.Data.ID != attemptID {
		t.Fatalf("StartAttempt() response = %#v", resp)
	}
	if resp.Data.Questions[0].Explanation == nil || *resp.Data.Questions[0].Explanation != explanation {
		t.Fatalf("StartAttempt() expected explanation %q, got %#v", explanation, resp.Data.Questions[0].Explanation)
	}
	if resp.Data.Questions[0].Options[0].IsCorrect == nil || !*resp.Data.Questions[0].Options[0].IsCorrect {
		t.Fatalf("StartAttempt() expected is_correct true, got %#v", resp.Data.Questions[0].Options[0].IsCorrect)
	}
}

func TestSubmitAttemptPropagatesModuleStatus(t *testing.T) {
	attemptID := uuid.New()
	questionID := uuid.New()
	optionID := uuid.New()
	repo := &serviceRepositoryStub{
		submitAttemptResult: &AttemptResult{
			AttemptID:    attemptID,
			Score:        100,
			IsPassed:     true,
			LessonStatus: "completed",
			ModuleStatus: "completed",
		},
	}
	svc := NewService(nil, repo)

	resp, err := svc.SubmitAttempt(context.Background(), uuid.New(), attemptID, uuid.New(), SubmitAttemptRequest{
		Answers: []SubmitAnswerRequest{{QuestionID: questionID, SelectedOptionID: &optionID}},
	})
	if err != nil {
		t.Fatalf("SubmitAttempt() error = %v", err)
	}
	if resp.Data.LessonStatus != "completed" || resp.Data.ModuleStatus != "completed" {
		t.Fatalf("expected lesson and module completed, got %+v", resp.Data)
	}
}

type activityRecorderStub struct {
	calls    []activity.RecordInput
	recordFn func(callIdx int, input activity.RecordInput) (activity.RecordResult, error)
}

func (s *activityRecorderStub) Record(_ context.Context, input activity.RecordInput) (activity.RecordResult, error) {
	idx := len(s.calls)
	s.calls = append(s.calls, input)
	if s.recordFn != nil {
		return s.recordFn(idx, input)
	}
	return activity.RecordResult{
		Recorded:      true,
		XPAwarded:     input.XP,
		TodayXP:       int(input.XP),
		DailyXPGoal:   20,
		CurrentStreak: 1,
	}, nil
}

func TestSubmitAttemptRecordsActivity(t *testing.T) {
	setID := uuid.New()
	attemptID := uuid.New()
	userID := uuid.New()
	lessonID := uuid.New()
	questionID := uuid.New()
	optionID := uuid.New()
	req := SubmitAttemptRequest{
		Answers: []SubmitAnswerRequest{{QuestionID: questionID, SelectedOptionID: &optionID}},
	}

	t.Run("non-completing quiz records only quiz_attempt (+10 XP)", func(t *testing.T) {
		repo := &serviceRepositoryStub{
			submitAttemptResult: &AttemptResult{
				AttemptID:    attemptID,
				LessonID:     &lessonID,
				Score:        80,
				IsPassed:     true,
				LessonStatus: "in_progress",
			},
		}
		recorder := &activityRecorderStub{
			recordFn: func(_ int, input activity.RecordInput) (activity.RecordResult, error) {
				return activity.RecordResult{
					Recorded:      true,
					XPAwarded:     input.XP,
					TodayXP:       10,
					DailyXPGoal:   50,
					CurrentStreak: 2,
				}, nil
			},
		}
		svc := NewService(nil, repo, recorder)

		resp, err := svc.SubmitAttempt(context.Background(), setID, attemptID, userID, req)
		if err != nil {
			t.Fatalf("SubmitAttempt() error = %v", err)
		}
		if len(recorder.calls) != 1 {
			t.Fatalf("expected 1 activity call, got %d", len(recorder.calls))
		}
		call := recorder.calls[0]
		if call.UserID != userID || call.Kind != activity.KindQuizAttempt || call.XP != activity.XPQuizAttempt || !call.DedupByLocalDay || call.OncePerRef || call.RefID == nil || *call.RefID != setID {
			t.Fatalf("unexpected activity call: %+v", call)
		}
		if resp.Data.Activity == nil || resp.Data.Activity.XPAwarded != 10 || resp.Data.Activity.TodayXP != 10 || resp.Data.Activity.DailyXPGoal != 50 || resp.Data.Activity.CurrentStreak != 2 {
			t.Fatalf("unexpected activity summary: %+v", resp.Data.Activity)
		}
	})

	t.Run("lesson-completing quiz records quiz_attempt + lesson_complete (+20 XP)", func(t *testing.T) {
		repo := &serviceRepositoryStub{
			submitAttemptResult: &AttemptResult{
				AttemptID:    attemptID,
				LessonID:     &lessonID,
				Score:        100,
				IsPassed:     true,
				LessonStatus: "completed",
			},
		}
		recorder := &activityRecorderStub{
			recordFn: func(callIdx int, input activity.RecordInput) (activity.RecordResult, error) {
				if callIdx == 0 {
					return activity.RecordResult{Recorded: true, XPAwarded: 10, TodayXP: 10, DailyXPGoal: 50, CurrentStreak: 2}, nil
				}
				return activity.RecordResult{Recorded: true, XPAwarded: 10, TodayXP: 20, DailyXPGoal: 50, CurrentStreak: 3}, nil
			},
		}
		svc := NewService(nil, repo, recorder)

		resp, err := svc.SubmitAttempt(context.Background(), setID, attemptID, userID, req)
		if err != nil {
			t.Fatalf("SubmitAttempt() error = %v", err)
		}
		if len(recorder.calls) != 2 {
			t.Fatalf("expected 2 activity calls, got %d", len(recorder.calls))
		}
		quizCall := recorder.calls[0]
		lessonCall := recorder.calls[1]
		if quizCall.Kind != activity.KindQuizAttempt || !quizCall.DedupByLocalDay || quizCall.RefID == nil || *quizCall.RefID != setID {
			t.Fatalf("unexpected quiz call: %+v", quizCall)
		}
		if lessonCall.Kind != activity.KindLessonComplete || !lessonCall.OncePerRef || lessonCall.DedupByLocalDay || lessonCall.XP != activity.XPLessonComplete || lessonCall.RefID == nil || *lessonCall.RefID != lessonID {
			t.Fatalf("unexpected lesson call: %+v", lessonCall)
		}
		if resp.Data.Activity == nil || resp.Data.Activity.XPAwarded != 20 || resp.Data.Activity.TodayXP != 20 || resp.Data.Activity.DailyXPGoal != 50 || resp.Data.Activity.CurrentStreak != 3 {
			t.Fatalf("unexpected combined activity summary: %+v", resp.Data.Activity)
		}
	})

	t.Run("already-claimed lesson awards only quiz XP (+10 XP)", func(t *testing.T) {
		repo := &serviceRepositoryStub{
			submitAttemptResult: &AttemptResult{
				AttemptID:    attemptID,
				LessonID:     &lessonID,
				Score:        100,
				IsPassed:     true,
				LessonStatus: "completed",
			},
		}
		recorder := &activityRecorderStub{
			recordFn: func(callIdx int, _ activity.RecordInput) (activity.RecordResult, error) {
				if callIdx == 0 {
					return activity.RecordResult{Recorded: true, XPAwarded: 10, TodayXP: 25, DailyXPGoal: 50, CurrentStreak: 4}, nil
				}
				return activity.RecordResult{Recorded: false, XPAwarded: 0, TodayXP: 25, DailyXPGoal: 50, CurrentStreak: 4}, nil
			},
		}
		svc := NewService(nil, repo, recorder)

		resp, err := svc.SubmitAttempt(context.Background(), setID, attemptID, userID, req)
		if err != nil {
			t.Fatalf("SubmitAttempt() error = %v", err)
		}
		if resp.Data.Activity == nil || resp.Data.Activity.XPAwarded != 10 || resp.Data.Activity.TodayXP != 25 || resp.Data.Activity.CurrentStreak != 4 {
			t.Fatalf("unexpected activity summary: %+v", resp.Data.Activity)
		}
	})

	t.Run("best-effort when activity recording fails", func(t *testing.T) {
		repo := &serviceRepositoryStub{
			submitAttemptResult: &AttemptResult{
				AttemptID:    attemptID,
				LessonID:     &lessonID,
				Score:        100,
				IsPassed:     true,
				LessonStatus: "completed",
			},
		}

		// Both fail -> SubmitAttempt still succeeds with Activity == nil
		bothFail := &activityRecorderStub{
			recordFn: func(_ int, _ activity.RecordInput) (activity.RecordResult, error) {
				return activity.RecordResult{}, errors.New("db error")
			},
		}
		resp, err := NewService(nil, repo, bothFail).SubmitAttempt(context.Background(), setID, attemptID, userID, req)
		if err != nil || !resp.Success {
			t.Fatalf("expected best-effort success, got resp=%+v err=%v", resp, err)
		}
		if resp.Data.Activity != nil {
			t.Fatalf("expected nil Activity when both fail, got %+v", resp.Data.Activity)
		}

		// Quiz fails, lesson succeeds -> Activity reflects lesson_complete
		quizFails := &activityRecorderStub{
			recordFn: func(callIdx int, _ activity.RecordInput) (activity.RecordResult, error) {
				if callIdx == 0 {
					return activity.RecordResult{}, errors.New("quiz fail")
				}
				return activity.RecordResult{Recorded: true, XPAwarded: 10, TodayXP: 10, DailyXPGoal: 20, CurrentStreak: 1}, nil
			},
		}
		resp2, err := NewService(nil, repo, quizFails).SubmitAttempt(context.Background(), setID, attemptID, userID, req)
		if err != nil || !resp2.Success {
			t.Fatalf("expected best-effort success, got resp=%+v err=%v", resp2, err)
		}
		if resp2.Data.Activity == nil || resp2.Data.Activity.XPAwarded != 10 {
			t.Fatalf("expected lesson summary when quiz fails, got %+v", resp2.Data.Activity)
		}
	})
}
