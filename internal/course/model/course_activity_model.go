package model

import "github.com/google/uuid"

type PracticeItem struct {
	SourceType string    `json:"source_type"`
	SourceID   uuid.UUID `json:"source_id"`
	Key        string    `json:"item_key"`
}

type LessonActivity struct {
	ID          uuid.UUID      `json:"id"`
	Kind        string         `json:"activity_type"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Mode        string         `json:"selection_mode"`
	PackageID   string         `json:"package_id"`
	Minutes     *int           `json:"estimated_minutes"`
	Published   bool           `json:"is_published"`
	Items       []PracticeItem `json:"items"`
}
