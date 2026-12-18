CREATE TABLE social_profiles (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    username text UNIQUE CHECK (username ~ '^[a-z0-9_]{3,30}$'),
    is_public boolean NOT NULL DEFAULT false,
    show_xp boolean NOT NULL DEFAULT false,
    show_streak boolean NOT NULL DEFAULT false,
    show_badges boolean NOT NULL DEFAULT false,
    CHECK (NOT is_public OR username IS NOT NULL)
);
CREATE TABLE league_players (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    opted_in boolean NOT NULL DEFAULT false,
    tier integer NOT NULL DEFAULT 1 CHECK (tier BETWEEN 1 AND 8)
);
CREATE TABLE league_periods (
    starts_at timestamptz PRIMARY KEY,
    settled_at timestamptz
);
CREATE TABLE league_groups (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    starts_at timestamptz NOT NULL REFERENCES league_periods,
    tier integer NOT NULL CHECK (tier BETWEEN 1 AND 8)
);
CREATE INDEX league_groups_period_tier ON league_groups(starts_at,tier,id);
CREATE TABLE league_memberships (
    user_id uuid REFERENCES users(id) ON DELETE CASCADE,
    starts_at timestamptz REFERENCES league_periods,
    group_id bigint REFERENCES league_groups NOT NULL,
    joined_at timestamptz NOT NULL,
    xp bigint NOT NULL DEFAULT 0 CHECK (xp >= 0),
    score_at timestamptz NOT NULL,
    withdrawn boolean NOT NULL DEFAULT false,
    final_rank int,
    final_size int,
    final_tier int,
    PRIMARY KEY (user_id, starts_at)
);
CREATE INDEX league_memberships_group ON league_memberships(group_id);
CREATE TABLE league_xp_events (
    event_id uuid PRIMARY KEY REFERENCES activity_events ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    starts_at timestamptz NOT NULL,
    earned_at timestamptz NOT NULL,
    kind text NOT NULL,
    ref_id uuid NOT NULL,
    league_day date NOT NULL,
    xp smallint NOT NULL CHECK (xp > 0),
    processed boolean NOT NULL DEFAULT false,
    UNIQUE(user_id, kind, ref_id, league_day)
);
CREATE INDEX league_pending ON league_xp_events(starts_at,earned_at,event_id) WHERE NOT processed;
CREATE INDEX league_credit_by_participant ON league_xp_events(user_id, starts_at, earned_at);

CREATE FUNCTION league_week(moment timestamptz) RETURNS timestamptz LANGUAGE sql IMMUTABLE AS $$
    SELECT (date_trunc('week', moment AT TIME ZONE 'Asia/Jakarta' - interval '4 hours') + interval '4 hours') AT TIME ZONE 'Asia/Jakarta'
$$;

CREATE FUNCTION queue_league_credit() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE moment timestamptz;
BEGIN
    IF NEW.xp = 0 OR NEW.ref_id IS NULL OR NEW.kind NOT IN
        ('lesson_complete','quiz_attempt','srs_new','srs_review','listening_attempt','jlpt_mock_attempt','mistake_review')
        OR NOT EXISTS (SELECT FROM league_players WHERE user_id = NEW.user_id AND opted_in) THEN
        RETURN NEW;
    END IF;

    -- Serialize the intake boundary, participation changes and weekly settlement.
    PERFORM pg_advisory_xact_lock(40041);
    IF NOT EXISTS (SELECT FROM league_players WHERE user_id = NEW.user_id AND opted_in) THEN
        RETURN NEW;
    END IF;

    moment := clock_timestamp();
    INSERT INTO league_xp_events(event_id,user_id,starts_at,earned_at,kind,ref_id,league_day,xp)
    VALUES (NEW.id, NEW.user_id, league_week(moment), moment, NEW.kind, NEW.ref_id,
            (moment AT TIME ZONE 'Asia/Jakarta' - interval '4 hours')::date, NEW.xp)
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END
$$;
CREATE TRIGGER record_league_credit AFTER INSERT ON activity_events
FOR EACH ROW EXECUTE FUNCTION queue_league_credit();

CREATE TABLE league_moderation_actions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    admin_id uuid REFERENCES users(id) ON DELETE SET NULL,
    user_id uuid NOT NULL,
    starts_at timestamptz NOT NULL,
    xp_delta bigint,
    reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
