CREATE TABLE achievement_target_overrides (
    code text PRIMARY KEY,
    targets bigint[] NOT NULL,
    admin_id uuid REFERENCES users(id) ON DELETE SET NULL,
    reason text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE achievement_target_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code text NOT NULL,
    targets bigint[] NOT NULL,
    admin_id uuid REFERENCES users(id) ON DELETE SET NULL,
    reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Access to identity and scoring data goes through the Go API, including on databases
-- where the public schema is exposed through Supabase PostgREST.
DO $$
DECLARE
    app_role text;
    relations constant text := 'course_completions, social_profiles, league_players, league_periods, league_groups, league_memberships, league_xp_events, league_moderation_actions, achievement_awards, achievement_showcases, achievement_refresh_queue, achievement_target_overrides, achievement_target_audit, course_certificates, certificate_corrections, certificate_audit';
    routines constant text := 'record_course_completion(uuid,uuid), apply_league_credits(timestamptz,integer), settle_league_week(timestamptz)';
BEGIN
    EXECUTE 'REVOKE ALL ON TABLE ' || relations || ' FROM PUBLIC';
    EXECUTE 'REVOKE EXECUTE ON FUNCTION ' || routines || ' FROM PUBLIC';
    FOR app_role IN SELECT rolname FROM pg_roles WHERE rolname IN ('anon','authenticated') LOOP
        EXECUTE format('REVOKE ALL ON TABLE %s FROM %I', relations, app_role);
        EXECUTE format('REVOKE EXECUTE ON FUNCTION %s FROM %I', routines, app_role);
    END LOOP;
END
$$;
