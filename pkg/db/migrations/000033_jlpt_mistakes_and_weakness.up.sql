-- Prioritas 3 Fase B: Bank Soal Salah (Mistake Bank) & Analisis Kelemahan

CREATE TYPE public.mistake_source_type AS ENUM (
    'jlpt_question',
    'lesson_question',
    'listening_item',
    'reading_question',
    'grammar_star'
);

CREATE TYPE public.mistake_source_context AS ENUM (
    'mock',
    'placement',
    'lesson',
    'choukai',
    'dokkai',
    'bunpou_star'
);

CREATE TYPE public.mistake_status AS ENUM (
    'active',
    'mastered',
    'archived'
);

CREATE TABLE public.mistake_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    source_type public.mistake_source_type NOT NULL,
    item_key text NOT NULL CHECK (length(btrim(item_key)) > 0),
    source_context public.mistake_source_context NOT NULL,
    level_code text NOT NULL DEFAULT '',
    section text NOT NULL DEFAULT '',
    mondai_type text NOT NULL DEFAULT '',
    status public.mistake_status NOT NULL DEFAULT 'active',
    wrong_count integer NOT NULL DEFAULT 1 CHECK (wrong_count >= 1),
    consecutive_correct_days smallint NOT NULL DEFAULT 0 CHECK (consecutive_correct_days >= 0 AND consecutive_correct_days <= 2),
    last_wrong_at timestamptz NOT NULL DEFAULT now(),
    last_correct_local_day date,
    mastered_at timestamptz,
    archived_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, source_type, item_key)
);

CREATE INDEX idx_mistake_items_user_status
    ON public.mistake_items (user_id, status, last_wrong_at DESC);

CREATE INDEX idx_mistake_items_user_filters
    ON public.mistake_items (user_id, status, source_type, level_code, section, mondai_type);

-- Unified graded answer telemetry for Weakness Analysis (per official mondai_type)
CREATE TABLE public.jlpt_mondai_answer_logs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    source_type public.mistake_source_type NOT NULL,
    source_context public.mistake_source_context NOT NULL,
    item_key text NOT NULL CHECK (length(btrim(item_key)) > 0),
    level_code text NOT NULL DEFAULT '',
    section public.jlpt_section NOT NULL,
    mondai_type public.jlpt_mondai_type NOT NULL,
    is_correct boolean NOT NULL,
    grammar_point_id uuid REFERENCES public.grammar_points(id) ON DELETE SET NULL,
    kanji_id uuid REFERENCES public.kanji(id) ON DELETE SET NULL,
    kotoba_id uuid REFERENCES public.kotoba_vocabularies(id) ON DELETE SET NULL,
    answered_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_jlpt_mondai_answer_logs_user_level
    ON public.jlpt_mondai_answer_logs (user_id, level_code, mondai_type);

CREATE INDEX idx_jlpt_mondai_answer_logs_user_wrong_links
    ON public.jlpt_mondai_answer_logs (user_id, is_correct)
    WHERE is_correct = false;

-- Cleanup triggers when underlying polymorphic items are deleted
CREATE OR REPLACE FUNCTION public.cleanup_mistakes_on_jlpt_question_delete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM public.mistake_items WHERE source_type = 'jlpt_question' AND item_key = OLD.id::text;
    RETURN OLD;
END;
$$;

CREATE TRIGGER trg_jlpt_questions_cleanup_mistakes
AFTER DELETE ON public.jlpt_questions
FOR EACH ROW EXECUTE FUNCTION public.cleanup_mistakes_on_jlpt_question_delete();

CREATE OR REPLACE FUNCTION public.cleanup_mistakes_on_lesson_question_delete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM public.mistake_items WHERE source_type = 'lesson_question' AND item_key = OLD.id::text;
    RETURN OLD;
END;
$$;

CREATE TRIGGER trg_questions_cleanup_mistakes
AFTER DELETE ON public.questions
FOR EACH ROW EXECUTE FUNCTION public.cleanup_mistakes_on_lesson_question_delete();

CREATE OR REPLACE FUNCTION public.cleanup_mistakes_on_listening_item_delete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM public.mistake_items WHERE source_type = 'listening_item' AND item_key = OLD.id::text;
    RETURN OLD;
END;
$$;

CREATE TRIGGER trg_listening_items_cleanup_mistakes
AFTER DELETE ON public.listening_items
FOR EACH ROW EXECUTE FUNCTION public.cleanup_mistakes_on_listening_item_delete();

CREATE OR REPLACE FUNCTION public.cleanup_mistakes_on_reading_question_delete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM public.mistake_items WHERE source_type = 'reading_question' AND item_key = OLD.id::text;
    RETURN OLD;
END;
$$;

CREATE TRIGGER trg_reading_questions_cleanup_mistakes
AFTER DELETE ON public.reading_questions
FOR EACH ROW EXECUTE FUNCTION public.cleanup_mistakes_on_reading_question_delete();

CREATE OR REPLACE FUNCTION public.cleanup_mistakes_on_grammar_example_delete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM public.mistake_items
    WHERE source_type = 'grammar_star'
      AND item_key = OLD.grammar_point_id::text || ':' || OLD.id::text;
    RETURN OLD;
END;
$$;

CREATE TRIGGER trg_grammar_examples_cleanup_mistakes
AFTER DELETE ON public.grammar_examples
FOR EACH ROW EXECUTE FUNCTION public.cleanup_mistakes_on_grammar_example_delete();

-- Expand activity_events.kind CHECK constraint to allow mistake_review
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
            'jlpt_mock_attempt',
            'mistake_review'
        )
    );
