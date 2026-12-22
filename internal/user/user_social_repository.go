package user

import (
	"context"

	"github.com/google/uuid"
	"nihon-no-hikari-api/internal/activity"
	"nihon-no-hikari-api/pkg/db"
)

type socialSettings struct {
	Username   *string `json:"username"`
	Public     bool    `json:"is_public"`
	ShowXP     bool    `json:"show_xp"`
	ShowStreak bool    `json:"show_streak"`
	ShowBadges bool    `json:"show_badges"`
}

type publicProfile struct {
	DisplayName  string                 `json:"display_name"`
	Username     string                 `json:"username"`
	AvatarURL    *string                `json:"avatar_url"`
	TotalXP      *int64                 `json:"total_xp"`
	AccountLevel *activity.AccountLevel `json:"account_level,omitempty"`
	Streak       *int                   `json:"streak"`
	Featured     []string               `json:"featured_badges"`
}

type socialRepository struct{ q db.Querier }

func (r socialRepository) settings(ctx context.Context, id uuid.UUID) (socialSettings, error) {
	var settings socialSettings
	err := r.q.QueryRow(ctx, `
        SELECT p.username,coalesce(p.is_public,false),coalesce(p.show_xp,false),
            coalesce(p.show_streak,false),coalesce(p.show_badges,false)
        FROM users u LEFT JOIN social_profiles p ON p.user_id=u.id WHERE u.id=$1
    `, id).Scan(&settings.Username, &settings.Public, &settings.ShowXP, &settings.ShowStreak, &settings.ShowBadges)
	return settings, err
}

func (r socialRepository) save(ctx context.Context, id uuid.UUID, p socialSettings) error {
	_, err := r.q.Exec(ctx, `
        INSERT INTO social_profiles(user_id,username,is_public,show_xp,show_streak,show_badges)
        VALUES ($1,$2,$3,$4,$5,$6)
        ON CONFLICT(user_id) DO UPDATE SET username=excluded.username,is_public=excluded.is_public,
        show_xp=excluded.show_xp,show_streak=excluded.show_streak,show_badges=excluded.show_badges
    `, id, p.Username, p.Public, p.ShowXP, p.ShowStreak, p.ShowBadges)
	return err
}

func (r socialRepository) publicProfile(ctx context.Context, username string) (publicProfile, error) {
	var profile publicProfile
	err := r.q.QueryRow(ctx, `
        SELECT u.display_name,p.username,u.avatar_url,
               CASE WHEN p.show_xp THEN coalesce((SELECT sum(xp) FROM activity_events WHERE user_id=u.id),0) END,
               CASE WHEN p.show_streak THEN coalesce(s.longest_streak,0) END,
               coalesce(CASE WHEN p.show_badges THEN a.codes END,ARRAY[]::text[])
        FROM social_profiles p JOIN users u ON u.id=p.user_id
        LEFT JOIN user_streaks s ON s.user_id=u.id
        LEFT JOIN achievement_showcases a ON a.user_id=u.id
        WHERE p.username=$1 AND p.is_public
    `, username).Scan(&profile.DisplayName, &profile.Username, &profile.AvatarURL, &profile.TotalXP, &profile.Streak, &profile.Featured)
	profile.AccountLevel = activity.VisibleLevel(profile.TotalXP)
	return profile, err
}
