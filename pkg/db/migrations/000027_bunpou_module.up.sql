CREATE TABLE public.grammar_topics (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    title text NOT NULL CHECK (length(btrim(title)) > 0),
    description text NOT NULL DEFAULT '',
    level_id uuid NOT NULL REFERENCES public.levels(id) ON DELETE RESTRICT,
    order_index integer NOT NULL DEFAULT 1 CHECK (order_index > 0),
    is_published boolean NOT NULL DEFAULT false,
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_grammar_topics_level_published_order
    ON public.grammar_topics (level_id, is_published, order_index, id);

CREATE TABLE public.grammar_points (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    topic_id uuid NOT NULL REFERENCES public.grammar_topics(id) ON DELETE CASCADE,
    level_id uuid NOT NULL REFERENCES public.levels(id) ON DELETE RESTRICT,
    pattern text NOT NULL CHECK (length(btrim(pattern)) > 0),
    meaning_short text NOT NULL CHECK (length(btrim(meaning_short)) > 0),
    formula jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(formula) = 'array'),
    explanation_html text NOT NULL DEFAULT '',
    notes_html text NOT NULL DEFAULT '',
    related_point_ids uuid[] NOT NULL DEFAULT '{}',
    order_index integer NOT NULL DEFAULT 1 CHECK (order_index > 0),
    is_published boolean NOT NULL DEFAULT false,
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_grammar_points_topic_order
    ON public.grammar_points (topic_id, is_published, order_index, id);

CREATE INDEX idx_grammar_points_level_published_order
    ON public.grammar_points (level_id, is_published, order_index, id);

CREATE TABLE public.grammar_examples (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    grammar_point_id uuid NOT NULL REFERENCES public.grammar_points(id) ON DELETE CASCADE,
    japanese text NOT NULL CHECK (length(btrim(japanese)) > 0),
    furigana jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(furigana) = 'array'),
    indonesian text NOT NULL CHECK (length(btrim(indonesian)) > 0),
    highlight_text text NOT NULL DEFAULT '',
    highlight_start integer CHECK (highlight_start IS NULL OR highlight_start >= 0),
    highlight_end integer CHECK (highlight_end IS NULL OR highlight_end >= 0),
    tokens text[] NOT NULL DEFAULT '{}',
    distractors text[] NOT NULL DEFAULT '{}',
    order_index integer NOT NULL DEFAULT 1 CHECK (order_index > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (
        (highlight_start IS NULL AND highlight_end IS NULL)
        OR (highlight_start IS NOT NULL AND highlight_end IS NOT NULL AND highlight_end > highlight_start)
    )
);

CREATE INDEX idx_grammar_examples_point_order
    ON public.grammar_examples (grammar_point_id, order_index, id);

CREATE OR REPLACE FUNCTION public.cleanup_srs_on_grammar_point_delete()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    DELETE FROM public.srs_cards
    WHERE item_type = 'grammar'
      AND item_id = OLD.id;
    RETURN OLD;
END;
$$;

CREATE TRIGGER trg_grammar_points_cleanup_srs
AFTER DELETE ON public.grammar_points
FOR EACH ROW
EXECUTE FUNCTION public.cleanup_srs_on_grammar_point_delete();

CREATE OR REPLACE FUNCTION public.cleanup_srs_on_grammar_topic_delete()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    DELETE FROM public.srs_cards
    WHERE source_type = 'grammar_topic'
      AND source_id = OLD.id;

    DELETE FROM public.srs_enrollments
    WHERE source_type = 'grammar_topic'
      AND source_id = OLD.id;

    RETURN OLD;
END;
$$;

CREATE TRIGGER trg_grammar_topics_cleanup_srs
AFTER DELETE ON public.grammar_topics
FOR EACH ROW
EXECUTE FUNCTION public.cleanup_srs_on_grammar_topic_delete();
