package activity

import (
	"math"
	"testing"
)

func TestAccountLevel(t *testing.T) {
	for xp, want := range map[int64]int64{0: 1, 49: 1, 50: 2, 124: 2, 125: 3, 1200: 9, 1350: 10, 126225: 100} {
		if got := CalculateLevel(xp); got.Level != want || got.Current+got.Remaining != got.Required {
			t.Fatalf("%d: %+v", xp, got)
		}
	}
	if CalculateLevel(1200).Percent != 40 || CalculateLevel(math.MaxInt64).Remaining <= 0 {
		t.Fatal("progress")
	}
	xp := int64(1200)
	t.Setenv("USER_LEVEL_ENABLED", "true")
	if VisibleLevel(nil) != nil || VisibleLevel(&xp).Level != 9 {
		t.Fatal("profile must follow XP visibility")
	}
	t.Setenv("USER_LEVEL_ENABLED", "false")
	if VisibleLevel(&xp) != nil || VisibleLevel(nil) != nil {
		t.Fatal("hidden profile")
	}
}
