package league

import "time"

var tiers = [8]string{"Bronze", "Silver", "Gold", "Emerald", "Sapphire", "Amethyst", "Diamond", "Shogun"}

func tierName(tier int) string {
	if tier < 1 {
		return tiers[0]
	}
	if tier > len(tiers) {
		return tiers[len(tiers)-1]
	}
	return tiers[tier-1]
}

type Entry struct {
	Rank          int     `json:"rank"`
	DisplayName   string  `json:"display_name"`
	Username      *string `json:"username"`
	AvatarURL     *string `json:"avatar_url"`
	XP            int64   `json:"xp"`
	Zone          string  `json:"zone"`
	IsCurrentUser bool    `json:"is_current_user"`
}

type Board struct {
	Enabled    bool      `json:"enabled"`
	StartsAt   time.Time `json:"starts_at"`
	EndsAt     time.Time `json:"ends_at"`
	ServerTime time.Time `json:"server_time"`
	Tier       string    `json:"tier"`
	Entries    []Entry   `json:"entries"`
}

type Result struct {
	StartsAt time.Time `json:"starts_at"`
	Tier     string    `json:"tier"`
	NextTier string    `json:"next_tier"`
	Rank     int       `json:"rank"`
	Size     int       `json:"size"`
	XP       int64     `json:"xp"`
}

func zones(n, tier int) (up, down int) {
	switch {
	case n >= 10:
		up, down = n/3, n/6
	case n >= 5:
		up = 1
	}
	if tier == 1 {
		down = 0
	}
	if tier == len(tiers) {
		up = 0
	}
	return
}
