CREATE TABLE user_lesson_activity_progress (
    user_id uuid REFERENCES users(id) ON DELETE CASCADE,
    activity_id uuid REFERENCES lesson_activities(id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    skipped boolean NOT NULL DEFAULT false,
    PRIMARY KEY(user_id,activity_id)
);
-- Completion is derived from the current published items, not XP awards.
CREATE TABLE user_lesson_activity_item_progress (
    user_id uuid REFERENCES users(id) ON DELETE CASCADE,
    activity_item_id uuid REFERENCES lesson_activity_items(id) ON DELETE CASCADE,
    completed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(user_id,activity_item_id)
);
CREATE TABLE user_learning_legacy_access (
    user_id uuid REFERENCES users(id) ON DELETE CASCADE,
    activity_type text NOT NULL,
    source_type text NOT NULL,
    source_id uuid NOT NULL,
    item_key text NOT NULL,
    access_reason text NOT NULL,
    granted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(user_id,activity_type,source_type,source_id,item_key)
);
CREATE VIEW learning_legacy_evidence AS
SELECT user_id,item_type::text AS source_type,item_id AS source_id,''::text AS item_key,'srs' AS reason,added_at AS at_time FROM srs_cards
UNION ALL SELECT user_id,item_type::text,item_id,'','review',reviewed_at FROM srs_review_logs
UNION ALL SELECT user_id,'listening',set_id,'','attempt',submitted_at FROM listening_attempts WHERE submitted_at IS NOT NULL
UNION ALL SELECT user_id,source_type::text,split_part(item_key,':',2)::uuid,item_key,'speaking',last_practiced_at
FROM speaking_best_scores WHERE split_part(item_key,':',2) ~* '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$'
UNION ALL SELECT user_id,split_part(kind::text,'_',1),ref_id,'','activity',created_at FROM activity_events
WHERE kind IN ('kanji_practice','grammar_practice','reading_complete','listening_attempt')
UNION ALL SELECT user_id,split_part(kind,'_',1),source_id,'','history',occurred_at FROM learning_activity_logs
WHERE kind IN ('grammar_practiced','kanji_practiced','reading_completed','listening_submitted')
UNION ALL SELECT user_id,CASE metadata->>'item_type' WHEN 'kotoba' THEN 'vocabulary' ELSE metadata->>'item_type' END,
    source_id,'','review_history',occurred_at FROM learning_activity_logs WHERE kind='srs_reviewed'
UNION ALL SELECT user_id,metadata->>'source_type',split_part(metadata->>'item_key',':',2)::uuid,
    metadata->>'item_key','speaking_history',occurred_at FROM learning_activity_logs
WHERE kind='speaking_assessed' AND split_part(metadata->>'item_key',':',2) ~* '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$';

CREATE FUNCTION preserve_learning_access(cutoff timestamptz) RETURNS bigint LANGUAGE sql AS $$
    WITH saved AS (
        INSERT INTO user_learning_legacy_access(user_id,activity_type,source_type,source_id,item_key,access_reason)
        -- Keep evidence even during temporary unpublishing. learning_grants
        -- always rechecks visibility and active level before returning it.
        SELECT e.user_id,CASE WHEN e.item_key<>'' THEN 'speaking' WHEN e.source_type='vocabulary' THEN 'kotoba' ELSE e.source_type END,
            e.source_type,e.source_id,e.item_key,e.reason
        FROM learning_legacy_evidence e
        WHERE e.at_time<=cutoff AND e.source_id IS NOT NULL AND e.source_type IS NOT NULL
        ON CONFLICT DO NOTHING RETURNING 1
    ) SELECT count(*) FROM saved
$$;
SELECT preserve_learning_access(now());

CREATE FUNCTION learning_grants(learner uuid)
RETURNS TABLE(activity_type text,source_type text,source_id uuid,item_key text)
LANGUAGE sql STABLE AS $$
    SELECT x.activity_type,x.source_type,x.source_id,x.item_key
    FROM published_learning_items x JOIN user_lesson_progress p ON p.lesson_id=x.lesson_id
    WHERE p.user_id=learner AND p.status='completed'
    UNION
    SELECT g.activity_type,g.source_type,g.source_id,g.item_key
    FROM user_learning_legacy_access g JOIN learning_content x USING(activity_type,source_type,source_id,item_key)
    JOIN levels l ON l.id=x.level_id WHERE g.user_id=learner AND l.is_active
$$;

CREATE FUNCTION record_learning_item() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    target text;
    identity_key text := '';
BEGIN
    CASE NEW.kind
        WHEN 'srs_reviewed' THEN
            IF NEW.metadata->>'item_type' IS DISTINCT FROM 'kotoba' THEN RETURN NEW; END IF;
            target := 'kotoba';
        WHEN 'kanji_practiced' THEN target := 'kanji';
        WHEN 'grammar_practiced' THEN
            IF NEW.metadata ? 'exercise_type' THEN RETURN NEW; END IF;
            target := 'grammar';
        WHEN 'reading_completed' THEN target := 'reading';
        WHEN 'listening_submitted' THEN target := 'listening';
        WHEN 'speaking_assessed' THEN
            target := 'speaking';
            identity_key := NEW.metadata->>'item_key';
        ELSE RETURN NEW;
    END CASE;
    INSERT INTO user_lesson_activity_item_progress(user_id,activity_item_id,completed_at)
    SELECT NEW.user_id,i.id,NEW.occurred_at
    FROM lesson_activity_items i JOIN lesson_activities a ON a.id=i.activity_id
    JOIN user_lesson_progress p ON p.user_id=NEW.user_id AND p.lesson_id=a.lesson_id AND p.status='completed'
    WHERE a.is_published AND a.order_index IS NOT NULL AND i.order_index IS NOT NULL
      AND a.activity_type=target AND i.item_key=identity_key
      AND ((target='speaking' AND i.source_type=NEW.metadata->>'source_type') OR
           (target<>'speaking' AND i.source_id=NEW.source_id))
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END $$;
CREATE INDEX lesson_item_progress_source ON lesson_activity_items(item_key,source_id);
CREATE TRIGGER learning_item_completed AFTER INSERT ON learning_activity_logs
FOR EACH ROW EXECUTE FUNCTION record_learning_item();
