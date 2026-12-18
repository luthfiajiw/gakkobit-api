CREATE TABLE learning_activity_logs (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    origin text NOT NULL,
    record_id uuid NOT NULL,
    kind text NOT NULL,
    source_id uuid,
    title text NOT NULL,
    level text,
    metadata jsonb NOT NULL DEFAULT '{}',
    receipt jsonb,
    search_text text NOT NULL DEFAULT '',
    occurred_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    is_backfilled boolean NOT NULL DEFAULT false,
    PRIMARY KEY (user_id, origin, record_id)
);

CREATE INDEX learning_activity_time ON learning_activity_logs (user_id, occurred_at DESC, origin, record_id);
CREATE INDEX learning_activity_kind_time ON learning_activity_logs (user_id, kind, occurred_at DESC);

-- The same projection is used for historical imports and live snapshots.
CREATE VIEW learning_history_sources AS
SELECT p.user_id, 'user_lesson_progress'::text AS origin, p.lesson_id AS record_id,
    'lesson_completed'::text AS kind, p.lesson_id AS source_id, l.title::text AS title, lv.code::text AS level,
    jsonb_build_object('course_title', c.title, 'module_title', m.title) AS metadata,
    concat_ws(' ', l.title, m.title, c.title) AS search_text, p.completed_at AS occurred_at
FROM user_lesson_progress p JOIN lessons l ON l.id = p.lesson_id
JOIN modules m ON m.id = l.module_id JOIN courses c ON c.id = m.course_id
LEFT JOIN levels lv ON lv.id = c.level_id
WHERE p.status = 'completed' AND p.completed_at IS NOT NULL
UNION ALL
SELECT c.user_id, 'course_completions', c.course_id, 'course_completed', c.course_id, c.course_title,
    c.level_code, '{}', c.course_title, c.completed_at
FROM course_completions c
UNION ALL
SELECT a.user_id, 'attempts', a.id, CASE q.kind WHEN 'final_exam' THEN 'exam_submitted' ELSE 'quiz_submitted' END,
    q.id, q.title, NULL,
    jsonb_strip_nulls(jsonb_build_object('score_percent', a.score, 'is_passed', a.is_passed, 'attempt_number', a.attempt_number)),
    q.title, a.submitted_at
FROM attempts a JOIN question_sets q ON q.id = a.question_set_id
WHERE a.status = 'submitted' AND a.submitted_at IS NOT NULL
UNION ALL
SELECT a.user_id, 'listening_attempts', a.id, 'listening_submitted', s.id, s.title, lv.code,
    jsonb_build_object('mode', a.mode, 'correct_count', a.correct_count, 'total_items', a.total_items, 'score_percent', a.score_percent),
    s.title, a.submitted_at
FROM listening_attempts a JOIN listening_sets s ON s.id = a.set_id JOIN levels lv ON lv.id = s.level_id
WHERE a.submitted_at IS NOT NULL
UNION ALL
SELECT a.user_id, 'jlpt_mock_attempts', a.id, 'jlpt_mock_completed', p.id, p.title, lv.code,
    jsonb_build_object('estimated_score', a.estimated_total_score, 'estimated_passed', a.estimated_passed, 'status', a.status),
    p.title, a.submitted_at
FROM jlpt_mock_attempts a JOIN jlpt_mock_packages p ON p.id = a.package_id JOIN levels lv ON lv.id = p.level_id
WHERE a.status IN ('submitted', 'expired') AND a.submitted_at IS NOT NULL
UNION ALL
SELECT a.user_id, 'jlpt_placement_attempts', a.id, 'placement_completed', NULL, 'Placement Test', NULLIF(a.recommended_level, ''),
    jsonb_strip_nulls(jsonb_build_object('highest_passed_stage', a.highest_passed_stage, 'recommended_level', NULLIF(a.recommended_level, ''))),
    'Placement Test', a.completed_at
FROM jlpt_placement_attempts a
WHERE a.status = 'completed' AND a.completed_at IS NOT NULL
UNION ALL
SELECT r.user_id, 'srs_review_logs', r.id, 'srs_reviewed', r.item_id,
    coalesce(v.kanji, k.character, g.pattern, 'Kartu tidak tersedia'), NULL,
    jsonb_strip_nulls(jsonb_build_object(
        'item_type', CASE r.item_type WHEN 'vocabulary' THEN 'kotoba' ELSE r.item_type::text END,
        'reading', coalesce(v.hiragana, nullif(concat_ws(' ', array_to_string(k.onyomi, ' '), array_to_string(k.kunyomi, ' ')), '')),
        'meaning', coalesce(v.translation, array_to_string(k.meanings_id, ', '), g.meaning_short),
        'rating', r.rating)),
    concat_ws(' ', v.kanji, v.hiragana, v.romaji, v.translation, t.title, k.character,
        array_to_string(k.onyomi, ' '), array_to_string(k.kunyomi, ' '), array_to_string(k.meanings_id, ' '), g.pattern, g.meaning_short),
    r.reviewed_at
FROM srs_review_logs r
LEFT JOIN kotoba_vocabularies v ON r.item_type = 'vocabulary' AND v.id = r.item_id
LEFT JOIN kotoba_topics t ON t.id = v.topic_id
LEFT JOIN kanji k ON r.item_type = 'kanji' AND k.id = r.item_id
LEFT JOIN grammar_points g ON r.item_type = 'grammar' AND g.id = r.item_id;

CREATE FUNCTION capture_learning_history() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    source_record uuid;
BEGIN
    IF TG_TABLE_NAME = 'user_lesson_progress' THEN
        source_record := NEW.lesson_id;
    ELSIF TG_TABLE_NAME = 'course_completions' THEN
        source_record := NEW.course_id;
    ELSE
        source_record := NEW.id;
    END IF;
    INSERT INTO learning_activity_logs
        (user_id, origin, record_id, kind, source_id, title, level, metadata, search_text, occurred_at)
    SELECT user_id, origin, record_id, kind, source_id, title, level, metadata, search_text, occurred_at
    FROM learning_history_sources
    WHERE origin = TG_TABLE_NAME AND user_id = NEW.user_id AND record_id = source_record
    ON CONFLICT (user_id, origin, record_id) DO NOTHING;
    RETURN NEW;
END;
$$;

CREATE TRIGGER learning_history_lesson AFTER INSERT OR UPDATE OF status, completed_at ON user_lesson_progress
    FOR EACH ROW WHEN (NEW.status = 'completed' AND NEW.completed_at IS NOT NULL) EXECUTE FUNCTION capture_learning_history();
CREATE TRIGGER learning_history_course AFTER INSERT ON course_completions
    FOR EACH ROW EXECUTE FUNCTION capture_learning_history();
CREATE TRIGGER learning_history_assessment AFTER INSERT OR UPDATE OF submitted_at ON attempts
    FOR EACH ROW WHEN (NEW.status = 'submitted' AND NEW.submitted_at IS NOT NULL) EXECUTE FUNCTION capture_learning_history();
CREATE TRIGGER learning_history_listening AFTER INSERT OR UPDATE OF submitted_at ON listening_attempts
    FOR EACH ROW WHEN (NEW.submitted_at IS NOT NULL) EXECUTE FUNCTION capture_learning_history();
CREATE TRIGGER learning_history_mock AFTER INSERT OR UPDATE OF submitted_at ON jlpt_mock_attempts
    FOR EACH ROW WHEN (NEW.status IN ('submitted', 'expired') AND NEW.submitted_at IS NOT NULL) EXECUTE FUNCTION capture_learning_history();
CREATE TRIGGER learning_history_placement AFTER INSERT OR UPDATE OF completed_at ON jlpt_placement_attempts
    FOR EACH ROW WHEN (NEW.status = 'completed' AND NEW.completed_at IS NOT NULL) EXECUTE FUNCTION capture_learning_history();
CREATE TRIGGER learning_history_review AFTER INSERT ON srs_review_logs
    FOR EACH ROW EXECUTE FUNCTION capture_learning_history();

INSERT INTO learning_activity_logs
    (user_id, origin, record_id, kind, source_id, title, level, metadata, search_text, occurred_at, is_backfilled)
SELECT user_id, origin, record_id, kind, source_id, title, level, metadata, search_text, occurred_at, true
FROM learning_history_sources
ON CONFLICT (user_id, origin, record_id) DO NOTHING;

-- These awards are only evidence of one completion; their scores and repeats were not stored.
INSERT INTO learning_activity_logs
    (user_id, origin, record_id, kind, source_id, title, level, search_text, occurred_at, is_backfilled)
SELECT e.user_id, 'activity_events', e.id,
    CASE e.kind WHEN 'kanji_practice' THEN 'kanji_practiced' WHEN 'grammar_practice' THEN 'grammar_practiced' ELSE 'reading_completed' END,
    e.ref_id, coalesce(k.character, g.pattern, r.title, 'Materi tidak tersedia'), lv.code,
    concat_ws(' ', k.character, array_to_string(k.meanings_id, ' '), g.pattern, g.meaning_short, r.title),
    e.created_at, true
FROM activity_events e
LEFT JOIN kanji k ON e.kind = 'kanji_practice' AND k.id = e.ref_id
LEFT JOIN grammar_points g ON e.kind = 'grammar_practice' AND g.id = e.ref_id
LEFT JOIN readings r ON e.kind = 'reading_complete' AND r.id = e.ref_id
LEFT JOIN levels lv ON lv.id = coalesce(k.level_id, g.level_id, r.level_id)
WHERE e.kind IN ('kanji_practice', 'grammar_practice', 'reading_complete');

INSERT INTO learning_activity_logs
    (user_id, origin, record_id, kind, title, level, metadata, search_text, occurred_at, is_backfilled)
SELECT b.user_id, 'speaking_best_scores',
    md5(concat_ws(':', b.source_type, b.item_key))::uuid,
    'speaking_assessed', coalesce(v.kanji, g.pattern, r.title, s.title, 'Latihan pelafalan'), l.code,
    jsonb_build_object('source_type', b.source_type),
    concat_ws(' ', v.kanji, v.hiragana, v.translation, g.pattern, r.title, s.title),
    b.last_practiced_at, true
FROM speaking_best_scores b
LEFT JOIN levels l ON l.id = b.level_id
LEFT JOIN kotoba_vocabularies v ON b.source_type = 'kotoba' AND v.id::text = split_part(b.item_key, ':', 2)
LEFT JOIN grammar_examples e ON b.source_type = 'grammar' AND e.id::text = split_part(b.item_key, ':', 2)
LEFT JOIN grammar_points g ON g.id = e.grammar_point_id
LEFT JOIN readings r ON b.source_type = 'reading' AND r.id::text = split_part(b.item_key, ':', 2)
LEFT JOIN listening_items i ON b.source_type = 'listening' AND i.id::text = split_part(b.item_key, ':', 2)
LEFT JOIN listening_sets s ON s.id = i.set_id
WHERE b.last_practiced_at IS NOT NULL;

CREATE TABLE mistake_review_sessions (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id uuid NOT NULL,
    item_ids uuid[] NOT NULL,
    answers jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, id)
);

-- The API authenticates history reads; do not expose raw rows through PostgREST.
REVOKE ALL ON learning_activity_logs, learning_history_sources, mistake_review_sessions FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION capture_learning_history() FROM PUBLIC;
DO $$
DECLARE
    app_role text;
BEGIN
    FOR app_role IN SELECT rolname FROM pg_roles WHERE rolname IN ('anon', 'authenticated') LOOP
        EXECUTE format('REVOKE ALL ON learning_activity_logs, learning_history_sources, mistake_review_sessions FROM %I', app_role);
        EXECUTE format('REVOKE EXECUTE ON FUNCTION capture_learning_history() FROM %I', app_role);
    END LOOP;
END;
$$;
