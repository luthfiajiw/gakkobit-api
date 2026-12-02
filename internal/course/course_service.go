package course

import (
	"context"
	"fmt"
	"log/slog"

	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/internal/course/model"
	"nihon-no-hikari-api/internal/question"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
)

type Service interface {
	ContentService
	PricingService
	GetList(ctx context.Context) (*model.ListCourseResponse, error)
	GetDetail(ctx context.Context, courseID, userID uuid.UUID) (*model.CourseDetailResponse, error)
	GetLessons(ctx context.Context, courseID, userID uuid.UUID) (*model.ListLessonResponse, error)
	GetLessonDetail(ctx context.Context, lessonID, userID uuid.UUID) (*model.LessonDetailResponse, error)
	UpsertModuleProgress(ctx context.Context, courseID, moduleID, userID uuid.UUID, req model.UpsertModuleProgressRequest) (*model.ModuleProgressResponse, error)
	UpsertLessonProgress(ctx context.Context, lessonID, userID uuid.UUID, req model.UpsertLessonProgressRequest) (*model.LessonProgressResponse, error)
}

func (s *service) UpsertLessonProgress(ctx context.Context, lessonID, userID uuid.UUID, req model.UpsertLessonProgressRequest) (*model.LessonProgressResponse, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", utils.ErrInvalidLessonProgress, err)
	}

	progress, err := s.repository.UpsertLessonProgress(ctx, lessonID, userID, req)
	if err != nil {
		return nil, err
	}

	if s.activityRecorder != nil && progress.Status == model.StatusCompleted {
		refID := lessonID
		recRes, recErr := s.activityRecorder.Record(ctx, activity.RecordInput{
			UserID:     userID,
			Kind:       activity.KindLessonComplete,
			RefID:      &refID,
			XP:         activity.XPLessonComplete,
			OncePerRef: true,
		})
		if recErr != nil {
			slog.Error("failed to record lesson completion activity", "user_id", userID, "lesson_id", lessonID, "error", recErr)
		} else {
			summary := recRes.AwardSummary()
			progress.Activity = &summary
		}
	}

	return &model.LessonProgressResponse{
		Success: true,
		Message: "progress pelajaran berhasil disimpan",
		Data:    *progress,
	}, nil
}

func (s *service) UpsertModuleProgress(ctx context.Context, courseID, moduleID, userID uuid.UUID, req model.UpsertModuleProgressRequest) (*model.ModuleProgressResponse, error) {
	if err := req.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", utils.ErrInvalidModuleProgress, err)
	}

	progress, err := s.repository.UpsertModuleProgress(ctx, courseID, moduleID, userID, req)
	if err != nil {
		return nil, err
	}

	return &model.ModuleProgressResponse{
		Success: true,
		Message: "progress modul berhasil disimpan",
		Data:    *progress,
	}, nil
}

func (s *service) GetDetail(ctx context.Context, courseID, userID uuid.UUID) (*model.CourseDetailResponse, error) {
	course, err := s.repository.GetCourseDetail(ctx, courseID, userID)
	if err != nil {
		return nil, err
	}

	return &model.CourseDetailResponse{
		Success: true,
		Message: "berhasil mendapatkan detail kursus",
		Data:    *course,
	}, nil
}

func (s *service) GetLessonDetail(ctx context.Context, lessonID, userID uuid.UUID) (*model.LessonDetailResponse, error) {
	lesson, err := s.repository.GetLessonDetail(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	questionSets, err := s.questionRepository.ListQuestionSets(ctx, lessonID, userID)
	if err != nil {
		return nil, err
	}
	lesson.QuestionSets = questionSets

	return &model.LessonDetailResponse{
		Success: true,
		Message: "berhasil mendapatkan detail pelajaran",
		Data:    *lesson,
	}, nil
}

func (s *service) GetLessons(ctx context.Context, courseID, userID uuid.UUID) (*model.ListLessonResponse, error) {
	lessons, err := s.repository.ListLessons(ctx, courseID, userID)
	if err != nil {
		return nil, err
	}

	return &model.ListLessonResponse{
		Success: true,
		Message: "berhasil mendapatkan daftar modul dan pelajaran",
		Data:    lessons,
	}, nil
}

type service struct {
	tx                 db.WithTx
	repository         Repository
	questionRepository QuestionReader
	activityRecorder   activity.Recorder
}

func NewService(tx db.WithTx, repository Repository, questionRepository QuestionReader, recorders ...activity.Recorder) Service {
	var recorder activity.Recorder
	if len(recorders) > 0 {
		recorder = recorders[0]
	}
	return &service{
		tx:                 tx,
		repository:         repository,
		questionRepository: questionRepository,
		activityRecorder:   recorder,
	}
}

func (s *service) GetList(ctx context.Context) (*model.ListCourseResponse, error) {
	courses, err := s.repository.List(ctx)
	if err != nil {
		return nil, err
	}

	return &model.ListCourseResponse{
		Success: true,
		Message: "berhasil mendapatkan daftar kursus",
		Data:    courses,
	}, nil
}

// QuestionReader is the read-only dependency used for lessons and the admin catalog.
type QuestionReader interface {
	question.CatalogReader
	ListQuestionSets(context.Context, uuid.UUID, uuid.UUID) ([]question.QuestionSet, error)
}
