package question

import (
	"context"
	"fmt"
	"log/slog"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

type Service interface {
	ContentService
	ListQuestionSets(ctx context.Context, lessonID, userID uuid.UUID) (*ListQuestionSetsResponse, error)
	ListModuleExams(ctx context.Context, moduleID, userID uuid.UUID) (*ListQuestionSetsResponse, error)
	GetQuestionSetDetail(ctx context.Context, questionSetID, userID uuid.UUID) (*QuestionSetDetailResponse, error)
	StartAttempt(ctx context.Context, questionSetID, userID uuid.UUID) (*StartAttemptResponse, error)
	AbandonAttempt(ctx context.Context, questionSetID, attemptID, userID uuid.UUID) (*AbandonAttemptResponse, error)
	SubmitAttempt(ctx context.Context, questionSetID, attemptID, userID uuid.UUID, req SubmitAttemptRequest) (*SubmitAttemptResponse, error)
	SetMistakeRecorder(r MistakeRecorder)
}

func (s *service) GetQuestionSetDetail(ctx context.Context, questionSetID, userID uuid.UUID) (*QuestionSetDetailResponse, error) {
	detail, err := s.repository.GetQuestionSetDetail(ctx, questionSetID, userID)
	if err != nil {
		return nil, err
	}
	return &QuestionSetDetailResponse{
		Success: true,
		Message: "berhasil mendapatkan detail question set",
		Data:    *detail,
	}, nil
}

type service struct {
	tx               db.WithTx
	repository       Repository
	activityRecorder activity.Recorder
	mistakeRecorder  MistakeRecorder
}

func (s *service) SetMistakeRecorder(r MistakeRecorder) {
	s.mistakeRecorder = r
}

func NewService(tx db.WithTx, repository Repository, recorders ...activity.Recorder) Service {
	var recorder activity.Recorder
	if len(recorders) > 0 {
		recorder = recorders[0]
	}
	return &service{
		tx:               tx,
		repository:       repository,
		activityRecorder: recorder,
	}
}

func (s *service) ListQuestionSets(ctx context.Context, lessonID, userID uuid.UUID) (*ListQuestionSetsResponse, error) {
	sets, err := s.repository.ListQuestionSets(ctx, lessonID, userID)
	if err != nil {
		return nil, err
	}
	return &ListQuestionSetsResponse{
		Success: true,
		Message: "berhasil mendapatkan question set pelajaran",
		Data:    sets,
	}, nil
}

func (s *service) ListModuleExams(ctx context.Context, moduleID, userID uuid.UUID) (*ListQuestionSetsResponse, error) {
	sets, err := s.repository.ListModuleExams(ctx, moduleID, userID)
	if err != nil {
		return nil, err
	}
	return &ListQuestionSetsResponse{Success: true, Message: "berhasil mendapatkan ujian module", Data: sets}, nil
}

func (s *service) StartAttempt(ctx context.Context, questionSetID, userID uuid.UUID) (*StartAttemptResponse, error) {
	attempt, err := s.repository.StartAttempt(ctx, questionSetID, userID)
	if err != nil {
		return nil, err
	}
	return &StartAttemptResponse{
		Success: true,
		Message: "attempt berhasil dimulai",
		Data:    *attempt,
	}, nil
}

func (s *service) AbandonAttempt(ctx context.Context, questionSetID, attemptID, userID uuid.UUID) (*AbandonAttemptResponse, error) {
	if err := s.repository.AbandonAttempt(ctx, questionSetID, attemptID, userID); err != nil {
		return nil, err
	}
	return &AbandonAttemptResponse{
		Success: true,
		Message: "attempt berhasil ditinggalkan",
	}, nil
}

func (s *service) SubmitAttempt(ctx context.Context, questionSetID, attemptID, userID uuid.UUID, req SubmitAttemptRequest) (*SubmitAttemptResponse, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", utils.ErrInvalidAttempt, err)
	}
	result, err := s.repository.SubmitAttempt(ctx, questionSetID, attemptID, userID, req)
	if err != nil {
		return nil, err
	}
	if s.mistakeRecorder != nil {
		for _, ans := range result.Answers {
			if !ans.IsCorrect && ans.QuestionType == QuestionTypeMultipleChoice {
				if recErr := s.mistakeRecorder.RecordLessonMistake(ctx, userID, ans.QuestionID); recErr != nil {
					slog.Error("failed to record lesson mistake", "user_id", userID, "question_id", ans.QuestionID, "error", recErr)
				}
			}
		}
	}
	if s.activityRecorder != nil {
		var summary *activity.AwardSummary

		quizRefID := questionSetID
		quizRes, recErr := s.activityRecorder.Record(ctx, activity.RecordInput{
			UserID:          userID,
			Kind:            activity.KindQuizAttempt,
			RefID:           &quizRefID,
			XP:              activity.XPQuizAttempt,
			DedupByLocalDay: true,
		})
		if recErr != nil {
			slog.Error("failed to record quiz attempt activity", "user_id", userID, "question_set_id", questionSetID, "error", recErr)
		} else {
			s := quizRes.AwardSummary()
			summary = &s
		}

		if result.LessonStatus == "completed" && result.LessonID != nil && *result.LessonID != uuid.Nil {
			lessonRefID := *result.LessonID
			lessonRes, lessonRecErr := s.activityRecorder.Record(ctx, activity.RecordInput{
				UserID:     userID,
				Kind:       activity.KindLessonComplete,
				RefID:      &lessonRefID,
				XP:         activity.XPLessonComplete,
				OncePerRef: true,
			})
			if lessonRecErr != nil {
				slog.Error("failed to record lesson completion activity", "user_id", userID, "lesson_id", lessonRefID, "error", lessonRecErr)
			} else if summary == nil {
				s := lessonRes.AwardSummary()
				summary = &s
			} else {
				summary.XPAwarded += lessonRes.XPAwarded
				summary.TodayXP = lessonRes.TodayXP
				summary.DailyXPGoal = lessonRes.DailyXPGoal
				summary.CurrentStreak = lessonRes.CurrentStreak
			}
		}

		result.Activity = summary
	}
	message := "attempt selesai, nilai belum memenuhi syarat kelulusan"
	if result.LessonStatus == "completed" {
		message = "selamat, lesson berhasil diselesaikan"
	} else if result.ModuleStatus == "completed" {
		message = "selamat, ujian module berhasil diselesaikan"
	} else if result.IsPassed {
		message = "attempt lulus, selesaikan question set lainnya"
	}
	return &SubmitAttemptResponse{
		Success: true,
		Message: message,
		Data:    *result,
	}, nil
}
