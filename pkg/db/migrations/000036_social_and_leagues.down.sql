DROP TRIGGER record_league_credit ON activity_events;
DROP FUNCTION queue_league_credit();
DROP FUNCTION league_week(timestamptz);
DROP TABLE league_moderation_actions, league_xp_events, league_memberships, league_groups, league_periods, league_players, social_profiles;
