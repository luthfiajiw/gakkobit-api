ALTER TABLE public.users
    ADD COLUMN timezone text NOT NULL DEFAULT 'Asia/Jakarta',
    ADD COLUMN timezone_manually_set boolean NOT NULL DEFAULT false,
    ADD COLUMN daily_new_limit smallint NOT NULL DEFAULT 10 CHECK (daily_new_limit BETWEEN 5 AND 30),
    ADD COLUMN daily_xp_goal smallint NOT NULL DEFAULT 20 CHECK (daily_xp_goal IN (10, 20, 50, 100));

CREATE TABLE public.srs_topic_enrollments (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    topic_id uuid NOT NULL REFERENCES public.kotoba_topics(id) ON DELETE CASCADE,
    enrolled_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, topic_id)
);

CREATE TABLE public.srs_cards (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    vocabulary_id uuid NOT NULL REFERENCES public.kotoba_vocabularies(id) ON DELETE CASCADE,
    topic_id uuid NOT NULL REFERENCES public.kotoba_topics(id) ON DELETE CASCADE,
    state smallint NOT NULL DEFAULT 0 CHECK (state BETWEEN 0 AND 3),
    stability double precision NOT NULL DEFAULT 0,
    difficulty double precision NOT NULL DEFAULT 0,
    elapsed_days integer NOT NULL DEFAULT 0,
    scheduled_days integer NOT NULL DEFAULT 0,
    reps integer NOT NULL DEFAULT 0,
    lapses integer NOT NULL DEFAULT 0,
    due_at timestamptz NOT NULL DEFAULT now(),
    last_review_at timestamptz,
    introduced_at timestamptz,
    added_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, vocabulary_id)
);

CREATE INDEX idx_srs_cards_user_due
    ON public.srs_cards (user_id, due_at)
    WHERE introduced_at IS NOT NULL;

CREATE INDEX idx_srs_cards_user_new
    ON public.srs_cards (user_id, added_at)
    WHERE introduced_at IS NULL;

CREATE INDEX idx_srs_cards_user_topic
    ON public.srs_cards (user_id, topic_id);

CREATE TABLE public.srs_review_logs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    vocabulary_id uuid REFERENCES public.kotoba_vocabularies(id) ON DELETE SET NULL,
    rating smallint NOT NULL CHECK (rating BETWEEN 1 AND 4),
    state_before smallint NOT NULL CHECK (state_before BETWEEN 0 AND 3),
    state_after smallint NOT NULL CHECK (state_after BETWEEN 0 AND 3),
    stability_after double precision NOT NULL,
    difficulty_after double precision NOT NULL,
    scheduled_days integer NOT NULL,
    duration_ms integer NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
    reviewed_at timestamptz NOT NULL DEFAULT now(),
    idempotency_key text NOT NULL,
    UNIQUE (user_id, idempotency_key)
);

CREATE INDEX idx_srs_review_logs_user_reviewed_at
    ON public.srs_review_logs (user_id, reviewed_at DESC);

CREATE TABLE public.activity_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('srs_review', 'srs_new', 'lesson_complete', 'quiz_attempt', 'backfill')),
    ref_id uuid,
    xp smallint NOT NULL DEFAULT 0 CHECK (xp >= 0),
    local_day date NOT NULL,
    idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, idempotency_key)
);

CREATE INDEX idx_activity_events_user_day
    ON public.activity_events (user_id, local_day DESC);

CREATE TABLE public.user_streaks (
    user_id uuid PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
    current_streak integer NOT NULL DEFAULT 0 CHECK (current_streak >= 0),
    longest_streak integer NOT NULL DEFAULT 0 CHECK (longest_streak >= 0),
    last_active_day date,
    streak_anchored_day date,
    freezes_available smallint NOT NULL DEFAULT 0 CHECK (freezes_available BETWEEN 0 AND 2),
    last_freeze_milestone integer NOT NULL DEFAULT 0 CHECK (last_freeze_milestone >= 0),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE public.streak_freeze_days (
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    day date NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, day)
);

-- One-time historical backfill from submitted attempts (0 XP, WIB 04:00 rollover)
INSERT INTO public.activity_events (id, user_id, kind, ref_id, xp, local_day, idempotency_key, created_at)
SELECT
    gen_random_uuid(),
    a.user_id,
    'backfill',
    a.id,
    0,
    ((a.submitted_at AT TIME ZONE 'Asia/Jakarta') - interval '4 hours')::date,
    'backfill:attempt:' || a.id::text,
    a.submitted_at
FROM public.attempts a
WHERE a.submitted_at IS NOT NULL
ON CONFLICT (user_id, idempotency_key) DO NOTHING;
