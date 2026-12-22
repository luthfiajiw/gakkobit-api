package model

import (
	"time"

	"github.com/google/uuid"
)

type PracticePrerequisite struct {
	Type        string    `json:"type"`
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	IsCompleted bool      `json:"is_completed"`
}

type PathNode struct {
	ID           uuid.UUID            `json:"id"`
	Type         string               `json:"type"`
	Title        string               `json:"title"`
	Status       string               `json:"status"`
	Minutes      int                  `json:"estimated_minutes"`
	Completed    int                  `json:"completed_items"`
	Total        int                  `json:"total_items"`
	Skipped      bool                 `json:"skipped"`
	Prerequisite PracticePrerequisite `json:"prerequisite"`
	Updated      time.Time            `json:"-"`
	UnlockedAt   time.Time            `json:"-"`
}

type PathSummary struct {
	Total     int `json:"total_activities"`
	Unlocked  int `json:"unlocked_activities"`
	Completed int `json:"completed_activities"`
	Minutes   int `json:"estimated_minutes"`
	Percent   int `json:"completion_percentage"`
}

func (s *PathSummary) Add(n PathNode) {
	s.Total++
	s.Minutes += n.Minutes
	if n.Status != "locked" {
		s.Unlocked++
	}
	if n.Status == "completed" {
		s.Completed++
	}
	s.Percent = s.Completed * 100 / s.Total
}

type PathUnit struct {
	ModuleID   uuid.UUID   `json:"module_id"`
	Title      string      `json:"title"`
	Order      int         `json:"order_index"`
	Summary    PathSummary `json:"summary"`
	Activities []PathNode  `json:"activities"`
}

type LearningPath struct {
	Courses               []Course    `json:"courses"`
	CourseID              uuid.UUID   `json:"course_id"`
	Units                 []PathUnit  `json:"units"`
	Summary               PathSummary `json:"summary"`
	RecommendedActivityID *uuid.UUID  `json:"recommended_activity_id"`
}
