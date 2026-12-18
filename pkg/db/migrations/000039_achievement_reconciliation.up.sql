CREATE TABLE achievement_refresh_queue (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    historical boolean NOT NULL DEFAULT false
);
CREATE INDEX achievement_refresh_order ON achievement_refresh_queue(queued_at,user_id);
INSERT INTO achievement_refresh_queue(user_id,historical) SELECT id,true FROM users;

CREATE FUNCTION queue_achievement_refresh() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO achievement_refresh_queue(user_id) VALUES(NEW.user_id)
    ON CONFLICT(user_id) DO UPDATE SET queued_at=clock_timestamp();
    RETURN NEW;
END
$$;

-- League intake takes the transaction lock before either writer updates this queue.
CREATE TRIGGER zz_achievement_activity AFTER INSERT ON activity_events
FOR EACH ROW EXECUTE FUNCTION queue_achievement_refresh();
CREATE TRIGGER achievement_course AFTER INSERT ON course_completions
FOR EACH ROW EXECUTE FUNCTION queue_achievement_refresh();
CREATE TRIGGER achievement_league_entry AFTER INSERT ON league_memberships
FOR EACH ROW EXECUTE FUNCTION queue_achievement_refresh();
CREATE TRIGGER achievement_league_result AFTER UPDATE OF final_rank ON league_memberships
FOR EACH ROW WHEN (NEW.final_rank IS NOT NULL) EXECUTE FUNCTION queue_achievement_refresh();
