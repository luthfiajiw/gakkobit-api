CREATE TYPE public.speaking_source_type AS ENUM ('kotoba', 'grammar', 'reading', 'listening');

CREATE TABLE public.speaking_best_scores (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    source_type public.speaking_source_type NOT NULL,
    item_key text NOT NULL CHECK (length(btrim(item_key)) > 0 AND length(item_key) <= 200),
    level_id uuid REFERENCES public.levels(id) ON DELETE SET NULL,
    best_overall_score real NOT NULL CHECK (best_overall_score >= 0 AND best_overall_score <= 100),
    best_accuracy_score real NOT NULL CHECK (best_accuracy_score >= 0 AND best_accuracy_score <= 100),
    best_fluency_score real NOT NULL CHECK (best_fluency_score >= 0 AND best_fluency_score <= 100),
    best_completeness_score real NOT NULL CHECK (best_completeness_score >= 0 AND best_completeness_score <= 100),
    attempts_count integer NOT NULL DEFAULT 1 CHECK (attempts_count >= 1),
    last_practiced_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, source_type, item_key)
);

CREATE INDEX idx_speaking_best_scores_user_level
    ON public.speaking_best_scores (user_id, level_id, source_type);

CREATE TABLE public.speaking_daily_usage (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    local_day date NOT NULL,
    used_count integer NOT NULL DEFAULT 0 CHECK (used_count >= 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, local_day)
);
