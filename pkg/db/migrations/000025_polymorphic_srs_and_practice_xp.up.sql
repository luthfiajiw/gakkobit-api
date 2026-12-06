CREATE TYPE public.srs_item_type AS ENUM ('vocabulary', 'kanji', 'grammar');
CREATE TYPE public.srs_source_type AS ENUM ('kotoba_topic', 'kanji_set', 'grammar_topic');

-- 1. Refactor srs_cards to polymorphic PK (user_id, item_type, item_id) with (source_type, source_id)
ALTER TABLE public.srs_cards
    ADD COLUMN item_type public.srs_item_type,
    ADD COLUMN item_id uuid,
    ADD COLUMN source_type public.srs_source_type,
    ADD COLUMN source_id uuid;

UPDATE public.srs_cards
SET item_type = 'vocabulary',
    item_id = vocabulary_id,
    source_type = 'kotoba_topic',
    source_id = topic_id;

ALTER TABLE public.srs_cards
    ALTER COLUMN item_type SET NOT NULL,
    ALTER COLUMN item_id SET NOT NULL,
    ALTER COLUMN source_type SET NOT NULL,
    ALTER COLUMN source_id SET NOT NULL;

DROP INDEX IF EXISTS public.idx_srs_cards_user_topic;

ALTER TABLE public.srs_cards
    DROP CONSTRAINT IF EXISTS srs_cards_pkey,
    DROP COLUMN vocabulary_id,
    DROP COLUMN topic_id;

ALTER TABLE public.srs_cards
    ADD CONSTRAINT srs_cards_pkey PRIMARY KEY (user_id, item_type, item_id);

-- Partial indexes idx_srs_cards_user_due and idx_srs_cards_user_new are preserved intact.
CREATE INDEX idx_srs_cards_user_source
    ON public.srs_cards (user_id, source_type, source_id);

CREATE INDEX idx_srs_cards_item
    ON public.srs_cards (item_type, item_id);

CREATE INDEX idx_srs_cards_source
    ON public.srs_cards (source_type, source_id);

-- 2. Refactor srs_topic_enrollments -> srs_enrollments(user_id, source_type, source_id, enrolled_at)
CREATE TABLE public.srs_enrollments (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    source_type public.srs_source_type NOT NULL,
    source_id uuid NOT NULL,
    enrolled_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, source_type, source_id)
);

CREATE INDEX idx_srs_enrollments_source
    ON public.srs_enrollments (source_type, source_id);

INSERT INTO public.srs_enrollments (user_id, source_type, source_id, enrolled_at)
SELECT user_id, 'kotoba_topic'::public.srs_source_type, topic_id, enrolled_at
FROM public.srs_topic_enrollments
ON CONFLICT (user_id, source_type, source_id) DO NOTHING;

DROP TABLE public.srs_topic_enrollments;

-- 3. Refactor srs_review_logs to polymorphic (item_type, item_id), preserving historical logs on item delete
ALTER TABLE public.srs_review_logs
    ADD COLUMN item_type public.srs_item_type,
    ADD COLUMN item_id uuid;

UPDATE public.srs_review_logs
SET item_type = 'vocabulary',
    item_id = vocabulary_id;

ALTER TABLE public.srs_review_logs
    ALTER COLUMN item_type SET NOT NULL,
    DROP COLUMN vocabulary_id;

-- 4. Cleanup triggers for polymorphic Kotoba SRS references (polymorphic FKs cannot CASCADE)
CREATE OR REPLACE FUNCTION public.cleanup_srs_on_kotoba_vocabulary_delete()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    DELETE FROM public.srs_cards
    WHERE item_type = 'vocabulary'
      AND item_id = OLD.id;
    RETURN OLD;
END;
$$;

CREATE TRIGGER trg_kotoba_vocabularies_cleanup_srs
AFTER DELETE ON public.kotoba_vocabularies
FOR EACH ROW
EXECUTE FUNCTION public.cleanup_srs_on_kotoba_vocabulary_delete();

CREATE OR REPLACE FUNCTION public.cleanup_srs_on_kotoba_topic_delete()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    DELETE FROM public.srs_cards
    WHERE source_type = 'kotoba_topic'
      AND source_id = OLD.id;

    DELETE FROM public.srs_enrollments
    WHERE source_type = 'kotoba_topic'
      AND source_id = OLD.id;

    RETURN OLD;
END;
$$;

CREATE TRIGGER trg_kotoba_topics_cleanup_srs
AFTER DELETE ON public.kotoba_topics
FOR EACH ROW
EXECUTE FUNCTION public.cleanup_srs_on_kotoba_topic_delete();

-- 5. Expand activity_events.kind CHECK constraint for Prioritas 2 practice kinds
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
