DROP TRIGGER achievement_league_result ON league_memberships;
DROP TRIGGER achievement_league_entry ON league_memberships;
DROP TRIGGER achievement_course ON course_completions;
DROP TRIGGER zz_achievement_activity ON activity_events;
DROP FUNCTION queue_achievement_refresh();
DROP TABLE achievement_refresh_queue;
