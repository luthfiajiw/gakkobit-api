CREATE TABLE course_completions (
    user_id uuid REFERENCES users(id) ON DELETE CASCADE,
    course_id uuid REFERENCES courses(id) ON DELETE RESTRICT,
    course_title text NOT NULL,
    level_code text NOT NULL,
    completed_at timestamptz NOT NULL,
    modules jsonb NOT NULL,
    assessment_passed boolean,
    PRIMARY KEY (user_id, course_id)
);

CREATE FUNCTION record_course_completion(learner uuid, course uuid) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM course_completions WHERE user_id = learner AND course_id = course) THEN
        RETURN;
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(learner::text || course::text, 31));
    INSERT INTO course_completions
    SELECT learner, c.id, c.title, l.code, max(p.completed_at),
           jsonb_agg(jsonb_build_object('id', m.id, 'title', m.title, 'completed_at', p.completed_at) ORDER BY m.id),
           CASE WHEN bool_or(exams.present) THEN true END
    FROM courses c
    JOIN levels l ON l.id = c.level_id
    JOIN modules m ON m.course_id = c.id AND m.is_published AND m.is_mandatory
    LEFT JOIN user_module_progress p ON p.module_id = m.id AND p.user_id = learner
    CROSS JOIN LATERAL (
        SELECT count(*) > 0 AS present,
               COALESCE(bool_and(EXISTS (
                   SELECT FROM attempts a JOIN question_sets v ON v.id = a.question_set_id
                   WHERE a.user_id = learner AND a.is_passed AND v.lineage_id = q.lineage_id
               )), true) AS passed
        FROM question_sets q
        WHERE q.module_id = m.id AND q.kind = 'final_exam' AND q.is_published AND q.archived_at IS NULL
    ) exams
    WHERE c.id = course AND c.is_published
    GROUP BY c.id, l.code
    HAVING bool_and(COALESCE(p.status = 'completed' AND p.completed_at IS NOT NULL, false) AND exams.passed)
    ON CONFLICT DO NOTHING;
END
$$;

CREATE FUNCTION check_course_after_module() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE course uuid;
BEGIN
    IF NEW.status = 'completed' THEN
        SELECT course_id INTO course FROM modules WHERE id = NEW.module_id AND is_mandatory AND is_published;
        IF course IS NOT NULL THEN
            PERFORM record_course_completion(NEW.user_id, course);
        END IF;
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER record_course_after_module
AFTER INSERT OR UPDATE OF status ON user_module_progress
FOR EACH ROW EXECUTE FUNCTION check_course_after_module();
