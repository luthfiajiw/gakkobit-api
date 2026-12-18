-- Rollback Prioritas 3 Fase A: Bank Soal JLPT & Simulasi Mock JLPT

DELETE FROM public.activity_events WHERE kind = 'jlpt_mock_attempt';

DO $$
DECLARE
    constraint_name text;
BEGIN
    FOR constraint_name IN
        SELECT c.conname
        FROM pg_constraint c
        JOIN pg_class t ON t.oid = c.conrelid
        JOIN pg_namespace n ON n.oid = t.relnamespace
        WHERE n.nspname = 'public'
          AND t.relname = 'activity_events'
          AND c.contype = 'c'
          AND (
              c.conname = 'activity_events_kind_check'
              OR pg_get_constraintdef(c.oid) ILIKE '%kind%'
          )
    LOOP
        EXECUTE format('ALTER TABLE public.activity_events DROP CONSTRAINT IF EXISTS %I', constraint_name);
    END LOOP;
END $$;

ALTER TABLE public.activity_events
    ADD CONSTRAINT activity_events_kind_check CHECK (
        kind IN (
            'srs_review',
            'srs_new',
            'lesson_complete',
            'quiz_attempt',
            'backfill',
            'kanji_practice',
            'grammar_practice',
            'reading_complete',
            'listening_attempt',
            'speaking_practice'
        )
    );

DROP TABLE IF EXISTS public.jlpt_mock_answers;
DROP TABLE IF EXISTS public.jlpt_mock_session_attempts;
DROP TABLE IF EXISTS public.jlpt_mock_attempts;

DROP TRIGGER IF EXISTS trg_jlpt_questions_prevent_assigned_mutation ON public.jlpt_questions;
DROP FUNCTION IF EXISTS public.prevent_assigned_jlpt_question_mutation();

DROP TRIGGER IF EXISTS trg_jlpt_mock_package_questions_exclusivity ON public.jlpt_mock_package_questions;
DROP FUNCTION IF EXISTS public.enforce_jlpt_mock_question_exclusivity();

DROP TABLE IF EXISTS public.jlpt_mock_package_questions;
DROP TABLE IF EXISTS public.jlpt_mock_package_sessions;
DROP TABLE IF EXISTS public.jlpt_mock_packages;
DROP TABLE IF EXISTS public.jlpt_questions;
DROP TABLE IF EXISTS public.jlpt_stimulus_groups;

DROP TYPE IF EXISTS public.jlpt_session_attempt_status;
DROP TYPE IF EXISTS public.jlpt_attempt_status;
DROP TYPE IF EXISTS public.jlpt_scored_section_code;
DROP TYPE IF EXISTS public.jlpt_timed_session_code;
DROP TYPE IF EXISTS public.jlpt_question_usage;
DROP TYPE IF EXISTS public.jlpt_mondai_type;
DROP TYPE IF EXISTS public.jlpt_section;
