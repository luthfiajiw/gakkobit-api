CREATE TABLE public.readings (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    title text NOT NULL CHECK (length(btrim(title)) > 0),
    level_id uuid NOT NULL REFERENCES public.levels(id) ON DELETE RESTRICT,
    order_index integer NOT NULL DEFAULT 1 CHECK (order_index > 0),
    body_raw text NOT NULL CHECK (length(btrim(body_raw)) > 0),
    annotation jsonb NOT NULL DEFAULT '{"paragraphs":[]}'::jsonb CHECK (jsonb_typeof(annotation) = 'object'),
    translations jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(translations) = 'array'),
    is_published boolean NOT NULL DEFAULT false,
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_readings_level_published_order
    ON public.readings (level_id, is_published, order_index, id);

CREATE TABLE public.reading_questions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    reading_id uuid NOT NULL REFERENCES public.readings(id) ON DELETE CASCADE,
    prompt_text text NOT NULL CHECK (length(btrim(prompt_text)) > 0),
    options jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(options) = 'array'),
    correct_index smallint NOT NULL CHECK (correct_index >= 0),
    explanation text NOT NULL DEFAULT '',
    order_index integer NOT NULL DEFAULT 1 CHECK (order_index > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_reading_questions_reading_order
    ON public.reading_questions (reading_id, order_index, id);
