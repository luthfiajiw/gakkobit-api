-- Rollback Prioritas 3 Fase B: Bank Soal Salah & Analisis Kelemahan

DELETE FROM public.activity_events WHERE kind = 'mistake_review';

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
            'speaking_practice',
            'jlpt_mock_attempt'
        )
    );

DROP TRIGGER IF EXISTS trg_grammar_examples_cleanup_mistakes ON public.grammar_examples;
DROP FUNCTION IF EXISTS public.cleanup_mistakes_on_grammar_example_delete();

DROP TRIGGER IF EXISTS trg_reading_questions_cleanup_mistakes ON public.reading_questions;
DROP FUNCTION IF EXISTS public.cleanup_mistakes_on_reading_question_delete();

DROP TRIGGER IF EXISTS trg_listening_items_cleanup_mistakes ON public.listening_items;
DROP FUNCTION IF EXISTS public.cleanup_mistakes_on_listening_item_delete();

DROP TRIGGER IF EXISTS trg_questions_cleanup_mistakes ON public.questions;
DROP FUNCTION IF EXISTS public.cleanup_mistakes_on_lesson_question_delete();

DROP TRIGGER IF EXISTS trg_jlpt_questions_cleanup_mistakes ON public.jlpt_questions;
DROP FUNCTION IF EXISTS public.cleanup_mistakes_on_jlpt_question_delete();

DROP TABLE IF EXISTS public.jlpt_mondai_answer_logs;
DROP TABLE IF EXISTS public.mistake_items;

DROP TYPE IF EXISTS public.mistake_status;
DROP TYPE IF EXISTS public.mistake_source_context;
DROP TYPE IF EXISTS public.mistake_source_type;
