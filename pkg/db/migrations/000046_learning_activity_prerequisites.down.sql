-- Do not silently drop module mappings or their learner history.
DO $$ BEGIN
    IF EXISTS (SELECT FROM lesson_activities WHERE module_id IS NOT NULL) THEN
        RAISE EXCEPTION 'Module activity mappings exist; roll back the application with flags and retain migration 46';
    END IF;
END $$;

CREATE OR REPLACE FUNCTION record_learning_item() RETURNS trigger LANGUAGE plpgsql AS $$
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

CREATE OR REPLACE FUNCTION learning_grants(learner uuid)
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

DROP FUNCTION completed_learning_prerequisite(uuid,uuid,uuid);
DROP VIEW learning_item_history,published_learning_items,published_learning_activities;
ALTER TABLE lesson_activities DROP COLUMN module_id, DROP COLUMN package_id, ALTER COLUMN lesson_id SET NOT NULL;

CREATE VIEW published_learning_items AS
SELECT a.id AS activity_id,a.lesson_id,i.id AS activity_item_id,i.order_index,c.id AS course_id,x.*
FROM lesson_activities a JOIN lesson_activity_items i ON i.activity_id=a.id
JOIN lessons s ON s.id=a.lesson_id JOIN modules m ON m.id=s.module_id
JOIN courses c ON c.id=m.course_id JOIN levels l ON l.id=c.level_id
JOIN learning_content x ON (x.activity_type,x.source_type,x.source_id,x.item_key,x.level_id)=
    (a.activity_type,i.source_type,i.source_id,i.item_key,c.level_id)
WHERE a.order_index IS NOT NULL AND i.order_index IS NOT NULL
    AND a.is_published AND s.is_published AND m.is_published AND c.is_published AND l.is_active;
