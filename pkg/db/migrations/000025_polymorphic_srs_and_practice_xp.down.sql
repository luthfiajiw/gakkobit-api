-- 1. Restore original activity_events.kind CHECK constraint
DELETE FROM public.activity_events
WHERE kind IN (
    'kanji_practice',
    'grammar_practice',
    'reading_complete',
    'listening_attempt',
    'speaking_practice'
);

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
        kind IN ('srs_review', 'srs_new', 'lesson_complete', 'quiz_attempt', 'backfill')
    );

-- 2. Drop Kotoba SRS cleanup triggers and functions
DROP TRIGGER IF EXISTS trg_kotoba_topics_cleanup_srs ON public.kotoba_topics;
DROP FUNCTION IF EXISTS public.cleanup_srs_on_kotoba_topic_delete();

DROP TRIGGER IF EXISTS trg_kotoba_vocabularies_cleanup_srs ON public.kotoba_vocabularies;
DROP FUNCTION IF EXISTS public.cleanup_srs_on_kotoba_vocabulary_delete();

-- 3. Restore srs_review_logs.vocabulary_id
ALTER TABLE public.srs_review_logs
    ADD COLUMN vocabulary_id uuid REFERENCES public.kotoba_vocabularies(id) ON DELETE SET NULL;

UPDATE public.srs_review_logs l
SET vocabulary_id = l.item_id
WHERE l.item_type = 'vocabulary'
  AND l.item_id IS NOT NULL
  AND EXISTS (
      SELECT 1
      FROM public.kotoba_vocabularies v
      WHERE v.id = l.item_id
  );

ALTER TABLE public.srs_review_logs
    DROP COLUMN item_type,
    DROP COLUMN item_id;

-- 4. Restore srs_topic_enrollments from srs_enrollments
CREATE TABLE public.srs_topic_enrollments (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    topic_id uuid NOT NULL REFERENCES public.kotoba_topics(id) ON DELETE CASCADE,
    enrolled_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, topic_id)
);

INSERT INTO public.srs_topic_enrollments (user_id, topic_id, enrolled_at)
SELECT e.user_id, e.source_id, e.enrolled_at
FROM public.srs_enrollments e
WHERE e.source_type = 'kotoba_topic'
  AND EXISTS (
      SELECT 1
      FROM public.kotoba_topics t
      WHERE t.id = e.source_id
  )
ON CONFLICT (user_id, topic_id) DO NOTHING;

DROP TABLE public.srs_enrollments;

-- 5. Restore srs_cards with vocabulary_id and topic_id
DELETE FROM public.srs_cards c
WHERE c.item_type <> 'vocabulary'
   OR c.source_type <> 'kotoba_topic'
   OR NOT EXISTS (SELECT 1 FROM public.kotoba_vocabularies v WHERE v.id = c.item_id)
   OR NOT EXISTS (SELECT 1 FROM public.kotoba_topics t WHERE t.id = c.source_id);

DROP INDEX IF EXISTS public.idx_srs_cards_source;
DROP INDEX IF EXISTS public.idx_srs_cards_item;
DROP INDEX IF EXISTS public.idx_srs_cards_user_source;

ALTER TABLE public.srs_cards
    ADD COLUMN vocabulary_id uuid,
    ADD COLUMN topic_id uuid;

UPDATE public.srs_cards
SET vocabulary_id = item_id,
    topic_id = source_id;

ALTER TABLE public.srs_cards
    DROP CONSTRAINT IF EXISTS srs_cards_pkey,
    DROP COLUMN item_type,
    DROP COLUMN item_id,
    DROP COLUMN source_type,
    DROP COLUMN source_id;

ALTER TABLE public.srs_cards
    ALTER COLUMN vocabulary_id SET NOT NULL,
    ALTER COLUMN topic_id SET NOT NULL,
    ADD CONSTRAINT srs_cards_vocabulary_id_fkey FOREIGN KEY (vocabulary_id) REFERENCES public.kotoba_vocabularies(id) ON DELETE CASCADE,
    ADD CONSTRAINT srs_cards_topic_id_fkey FOREIGN KEY (topic_id) REFERENCES public.kotoba_topics(id) ON DELETE CASCADE,
    ADD CONSTRAINT srs_cards_pkey PRIMARY KEY (user_id, vocabulary_id);

CREATE INDEX idx_srs_cards_user_topic
    ON public.srs_cards (user_id, topic_id);

-- 6. Drop polymorphic SRS enum types
DROP TYPE IF EXISTS public.srs_source_type;
DROP TYPE IF EXISTS public.srs_item_type;
