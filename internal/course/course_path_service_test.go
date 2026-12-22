package course

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"nihon-no-hikari-api/internal/course/model"
)

func TestPathRecommendation(t *testing.T) {
	earlier := time.Unix(100, 0)
	later := earlier.Add(time.Hour)
	nodes := []model.PathNode{
		{ID: uuid.New(), Status: "locked"},
		{ID: uuid.New(), Status: "available", UnlockedAt: earlier},
		{ID: uuid.New(), Status: "available", UnlockedAt: later},
		{ID: uuid.New(), Status: "in_progress", Updated: earlier},
		{ID: uuid.New(), Status: "in_progress", Updated: later},
	}
	units := []model.PathUnit{{Activities: nodes}}
	expect := func(i int) {
		t.Helper()
		if got := recommend(units); got == nil || *got != nodes[i].ID {
			t.Fatalf("want index %d, got %v", i, got)
		}
	}
	expect(4)
	nodes[4].Skipped = true
	expect(3)
	nodes[3].Status = "completed"
	expect(2)
	nodes[2].UnlockedAt = earlier
	expect(1)
	nodes[1].Skipped = true
	nodes[2].Status = "completed"
	if recommend(units) != nil {
		t.Fatal("no accessible, incomplete, unskipped activity")
	}
}
