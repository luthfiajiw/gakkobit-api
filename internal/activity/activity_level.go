package activity

import "os"

type AccountLevel struct {
	Level     int64  `json:"level"`
	Minimum   int64  `json:"current_level_min_xp"`
	Next      uint64 `json:"next_level_min_xp"`
	Current   int64  `json:"current_xp"`
	Required  int64  `json:"required_xp"`
	Remaining int64  `json:"remaining_xp"`
	Percent   int64  `json:"progress_percentage"`
}

// Use unsigned thresholds: the next boundary may exceed MaxInt64.
func minimum(level uint64) uint64 { return (level - 1) * (level + 2) / 2 * 25 }

func CalculateLevel(total int64) AccountLevel {
	if total < 0 {
		total = 0
	}
	lo, hi := uint64(1), uint64(1_000_000_000)
	for lo+1 < hi {
		mid := (lo + hi) / 2
		if minimum(mid) <= uint64(total) {
			lo = mid
		} else {
			hi = mid
		}
	}
	base, next := minimum(lo), minimum(lo+1)
	current, required := total-int64(base), int64(next-base)
	return AccountLevel{int64(lo), int64(base), next, current, required, required - current, current * 100 / required}
}

func VisibleLevel(total *int64) *AccountLevel {
	if total == nil || os.Getenv("USER_LEVEL_ENABLED") == "false" {
		return nil
	}
	level := CalculateLevel(*total)
	return &level
}
