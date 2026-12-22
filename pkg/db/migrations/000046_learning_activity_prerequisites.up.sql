ALTER TABLE lesson_activities
    ALTER COLUMN lesson_id DROP NOT NULL,
    ADD COLUMN module_id uuid REFERENCES modules(id) ON DELETE CASCADE,
    ADD COLUMN package_id text NOT NULL DEFAULT '',
    ADD CONSTRAINT learning_activity_one_parent CHECK (num_nonnulls(lesson_id,module_id)=1),
    ADD CONSTRAINT learning_activity_module_order UNIQUE(module_id,order_index) DEFERRABLE INITIALLY DEFERRED;

CREATE VIEW published_learning_activities AS
SELECT a.id,a.lesson_id,m.id AS module_id,c.id AS course_id,c.level_id,
       a.activity_type,a.title,a.description,a.estimated_minutes,a.order_index,
       s.order_index AS lesson_order,coalesce(s.title,m.title) AS prerequisite_title
FROM lesson_activities a LEFT JOIN lessons s ON s.id=a.lesson_id
JOIN modules m ON m.id=coalesce(a.module_id,s.module_id)
JOIN courses c ON c.id=m.course_id JOIN levels l ON l.id=c.level_id
WHERE a.order_index IS NOT NULL AND a.is_published AND (a.lesson_id IS NULL OR s.is_published)
    AND m.is_published AND c.is_published AND l.is_active;

CREATE OR REPLACE VIEW published_learning_items AS
SELECT a.id AS activity_id,a.lesson_id,i.id AS activity_item_id,i.order_index,a.course_id,x.*,a.module_id
FROM published_learning_activities a JOIN lesson_activity_items i ON i.activity_id=a.id
JOIN learning_content x ON (x.activity_type,x.source_type,x.source_id,x.item_key,x.level_id)=
    (a.activity_type,i.source_type,i.source_id,i.item_key,a.level_id)
WHERE i.order_index IS NOT NULL;

CREATE FUNCTION completed_learning_prerequisite(learner uuid, lesson uuid, module uuid)
RETURNS timestamptz LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN lesson IS NOT NULL THEN (
        SELECT coalesce(p.completed_at,p.updated_at) FROM user_lesson_progress p
        WHERE p.user_id=learner AND p.lesson_id=lesson AND p.status='completed'
    ) ELSE (
        SELECT coalesce(p.completed_at,p.updated_at) FROM user_module_progress p
        WHERE p.user_id=learner AND p.module_id=module AND p.status='completed'
    ) END
$$;

CREATE OR REPLACE FUNCTION learning_grants(learner uuid)
RETURNS TABLE(activity_type text,source_type text,source_id uuid,item_key text)
LANGUAGE sql STABLE AS $$
    SELECT x.activity_type,x.source_type,x.source_id,x.item_key
    FROM published_learning_items x
    WHERE completed_learning_prerequisite(learner,x.lesson_id,x.module_id) IS NOT NULL
    UNION
    SELECT g.activity_type,g.source_type,g.source_id,g.item_key
    FROM user_learning_legacy_access g JOIN learning_content x USING(activity_type,source_type,source_id,item_key)
    JOIN levels l ON l.id=x.level_id WHERE g.user_id=learner AND l.is_active
$$;

-- Use the same valid completion events for the catalog and the path.
CREATE VIEW learning_item_history AS
SELECT user_id,occurred_at,
    CASE kind WHEN 'srs_reviewed' THEN 'vocabulary' WHEN 'speaking_assessed' THEN metadata->>'source_type'
        ELSE split_part(kind,'_',1) END AS source_type,
    CASE WHEN kind='speaking_assessed' AND split_part(metadata->>'item_key',':',2) ~* '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$'
        THEN split_part(metadata->>'item_key',':',2)::uuid ELSE source_id END AS source_id,
    CASE WHEN kind='speaking_assessed' THEN metadata->>'item_key' ELSE '' END AS item_key,
    origin,record_id
FROM learning_activity_logs
WHERE (kind='srs_reviewed' AND metadata->>'item_type'='kotoba')
    OR kind IN ('kanji_practiced','reading_completed','listening_submitted')
    OR (kind='grammar_practiced' AND NOT (metadata ? 'exercise_type'))
    OR (kind='speaking_assessed' AND split_part(metadata->>'item_key',':',2) ~* '^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$');

CREATE OR REPLACE FUNCTION record_learning_item() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO user_lesson_activity_item_progress(user_id,activity_item_id,completed_at)
    SELECT NEW.user_id,x.activity_item_id,NEW.occurred_at
    FROM learning_item_history h JOIN published_learning_items x USING(source_type,source_id,item_key)
    WHERE (h.user_id,h.origin,h.record_id)=(NEW.user_id,NEW.origin,NEW.record_id)
      AND completed_learning_prerequisite(NEW.user_id,x.lesson_id,x.module_id) IS NOT NULL
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END $$;
