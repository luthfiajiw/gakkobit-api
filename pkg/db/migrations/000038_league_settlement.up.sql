CREATE FUNCTION apply_league_credits(week timestamptz, batch_size integer) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    credit league_xp_events%ROWTYPE;
    current_tier integer;
    cohort bigint;
BEGIN
    FOR credit IN SELECT * FROM league_xp_events
        WHERE starts_at=week AND NOT processed ORDER BY earned_at,event_id LIMIT batch_size
    LOOP
        SELECT group_id INTO cohort FROM league_memberships WHERE user_id=credit.user_id AND starts_at=week;
        IF cohort IS NULL THEN
            SELECT tier INTO current_tier FROM league_players WHERE user_id=credit.user_id;
            SELECT g.id INTO cohort FROM league_groups g
            WHERE g.starts_at=week AND g.tier=current_tier
              AND (SELECT count(*) FROM league_memberships m WHERE m.group_id=g.id)<30
            ORDER BY g.id LIMIT 1;
            IF cohort IS NULL THEN
                INSERT INTO league_groups(starts_at,tier) VALUES(week,current_tier) RETURNING id INTO cohort;
            END IF;
            INSERT INTO league_memberships(user_id,starts_at,group_id,joined_at,score_at)
            VALUES(credit.user_id,week,cohort,credit.earned_at,credit.earned_at);
        END IF;
        UPDATE league_memberships SET xp=xp+credit.xp,score_at=GREATEST(score_at,credit.earned_at)
        WHERE user_id=credit.user_id AND starts_at=week AND NOT withdrawn;
        UPDATE league_xp_events SET processed=true WHERE event_id=credit.event_id;
    END LOOP;
END
$$;

CREATE FUNCTION settle_league_week(week timestamptz) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS(SELECT FROM league_xp_events WHERE starts_at=week AND NOT processed) THEN RETURN; END IF;
    WITH ranked AS (
        SELECT m.user_id,g.tier,
          row_number() OVER (PARTITION BY m.group_id ORDER BY xp DESC,score_at,joined_at,user_id)::int AS rank,
          count(*) OVER (PARTITION BY m.group_id)::int AS size
        FROM league_memberships m JOIN league_groups g ON g.id=m.group_id
        WHERE m.starts_at=week AND NOT m.withdrawn AND m.final_rank IS NULL
    ), finalized AS (
        UPDATE league_memberships m SET final_rank=r.rank, final_size=r.size,
            final_tier=CASE
                WHEN r.tier<8 AND r.rank<=CASE WHEN r.size>=10 THEN r.size/3 WHEN r.size>=5 THEN 1 ELSE 0 END THEN r.tier+1
                WHEN r.tier>1 AND r.size>=10 AND r.rank>r.size-r.size/6 THEN r.tier-1
                ELSE r.tier END
        FROM ranked r WHERE m.user_id=r.user_id AND m.starts_at=week
        RETURNING m.user_id,m.final_tier
    )
    UPDATE league_players p SET tier=f.final_tier FROM finalized f WHERE p.user_id=f.user_id;
    UPDATE league_periods SET settled_at=clock_timestamp() WHERE starts_at=week AND settled_at IS NULL;
END
$$;
