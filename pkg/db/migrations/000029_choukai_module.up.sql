CREATE TYPE public.listening_item_type AS ENUM ('kadai', 'point', 'gaiyou', 'hatsuwa', 'sokuji', 'tougou');
CREATE TYPE public.listening_attempt_mode AS ENUM ('practice', 'simulation');

CREATE TABLE public.listening_media (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('audio', 'image')),
    bucket text NOT NULL CHECK (length(btrim(bucket)) > 0),
    object_path text NOT NULL CHECK (length(btrim(object_path)) > 0),
    mime_type text NOT NULL CHECK (
        (kind = 'audio' AND mime_type = 'audio/mpeg')
        OR (kind = 'image' AND mime_type IN ('image/png', 'image/jpeg', 'image/webp'))
    ),
    size_bytes bigint NOT NULL CHECK (size_bytes > 0),
    uploaded_by uuid REFERENCES public.users(id) ON DELETE SET NULL,
    status text NOT NULL DEFAULT 'ready' CHECK (status IN ('uploading', 'ready', 'deleting')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (bucket, object_path)
);

CREATE TABLE public.listening_sets (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    title text NOT NULL CHECK (length(btrim(title)) > 0),
    description text NOT NULL DEFAULT '',
    level_id uuid NOT NULL REFERENCES public.levels(id) ON DELETE RESTRICT,
    item_type public.listening_item_type NOT NULL,
    order_index integer NOT NULL DEFAULT 1 CHECK (order_index > 0),
    is_published boolean NOT NULL DEFAULT false,
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_listening_sets_level_type_published_order
    ON public.listening_sets (level_id, item_type, is_published, order_index, id);

CREATE TABLE public.listening_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    set_id uuid NOT NULL REFERENCES public.listening_sets(id) ON DELETE CASCADE,
    item_type public.listening_item_type NOT NULL,
    order_index integer NOT NULL DEFAULT 1 CHECK (order_index > 0),
    prompt_text text NOT NULL CHECK (length(btrim(prompt_text)) > 0),
    question_position text NOT NULL DEFAULT 'after' CHECK (question_position IN ('before', 'after', 'both')),
    script jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(script) = 'array'),
    script_hash text NOT NULL DEFAULT '',
    audio_media_id uuid REFERENCES public.listening_media(id) ON DELETE SET NULL,
    situation_image_media_id uuid REFERENCES public.listening_media(id) ON DELETE SET NULL,
    options jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(options) = 'array'),
    correct_index smallint NOT NULL CHECK (correct_index >= 0),
    explanation_html text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_listening_items_set_order
    ON public.listening_items (set_id, order_index, id);

CREATE TABLE public.listening_attempts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    set_id uuid NOT NULL REFERENCES public.listening_sets(id) ON DELETE CASCADE,
    mode public.listening_attempt_mode NOT NULL,
    total_items integer NOT NULL CHECK (total_items >= 0),
    correct_count integer NOT NULL DEFAULT 0 CHECK (correct_count >= 0),
    score_percent numeric(5,2) NOT NULL DEFAULT 0 CHECK (score_percent >= 0 AND score_percent <= 100),
    started_at timestamptz NOT NULL DEFAULT now(),
    submitted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_listening_attempts_user_set
    ON public.listening_attempts (user_id, set_id, created_at DESC);

CREATE TABLE public.listening_answers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    attempt_id uuid NOT NULL REFERENCES public.listening_attempts(id) ON DELETE CASCADE,
    item_id uuid NOT NULL REFERENCES public.listening_items(id) ON DELETE CASCADE,
    selected_index smallint NOT NULL CHECK (selected_index >= 0),
    is_correct boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (attempt_id, item_id)
);
