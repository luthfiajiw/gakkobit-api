-- Prioritas 3 Fase C: Placement Test (Kana -> N5 -> N4 -> N3 -> N2 -> N1)

CREATE TYPE public.jlpt_placement_stage AS ENUM (
    'kana',
    'N5',
    'N4',
    'N3',
    'N2',
    'N1'
);

CREATE TYPE public.jlpt_placement_status AS ENUM (
    'in_progress',
    'completed',
    'abandoned'
);

CREATE TYPE public.jlpt_placement_stage_status AS ENUM (
    'in_progress',
    'passed',
    'failed'
);

-- Extend jlpt_questions to cleanly support the 'kana' placement stage without altering mock blueprints
ALTER TABLE public.jlpt_questions
    ADD COLUMN placement_stage public.jlpt_placement_stage;

ALTER TABLE public.jlpt_questions
    ALTER COLUMN level_id DROP NOT NULL;

-- Backfill placement_stage for any existing usage='placement' rows
UPDATE public.jlpt_questions q
SET placement_stage = UPPER(l.code)::public.jlpt_placement_stage
FROM public.levels l
WHERE q.usage = 'placement'
  AND q.level_id = l.id
  AND q.placement_stage IS NULL
  AND UPPER(l.code) IN ('N5', 'N4', 'N3', 'N2', 'N1');

ALTER TABLE public.jlpt_questions
    ADD CONSTRAINT chk_jlpt_questions_level_or_kana_placement CHECK (
        (usage = 'placement' AND placement_stage = 'kana')
        OR level_id IS NOT NULL
    );

CREATE INDEX idx_jlpt_questions_placement_stage
    ON public.jlpt_questions (placement_stage, is_active)
    WHERE usage = 'placement';

-- Persist latest placement level & onboarding dismissal on users
ALTER TABLE public.users
    ADD COLUMN placement_level varchar(16),
    ADD COLUMN placement_completed_at timestamptz,
    ADD COLUMN placement_onboarding_dismissed_at timestamptz;

-- Placement attempts
CREATE TABLE public.jlpt_placement_attempts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    status public.jlpt_placement_status NOT NULL DEFAULT 'in_progress',
    current_stage public.jlpt_placement_stage NOT NULL DEFAULT 'kana',
    highest_passed_stage public.jlpt_placement_stage,
    current_level varchar(16) NOT NULL DEFAULT '',
    recommended_level varchar(16) NOT NULL DEFAULT '',
    skill_breakdown jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(skill_breakdown) = 'array'),
    started_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_jlpt_placement_attempts_user
    ON public.jlpt_placement_attempts (user_id, created_at DESC);

CREATE INDEX idx_jlpt_placement_attempts_completed
    ON public.jlpt_placement_attempts (user_id, completed_at DESC)
    WHERE status = 'completed';

-- Per-stage attempts inside a placement attempt
CREATE TABLE public.jlpt_placement_stage_attempts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    attempt_id uuid NOT NULL REFERENCES public.jlpt_placement_attempts(id) ON DELETE CASCADE,
    stage_code public.jlpt_placement_stage NOT NULL,
    stage_order smallint NOT NULL CHECK (stage_order >= 0),
    question_ids uuid[] NOT NULL DEFAULT '{}',
    status public.jlpt_placement_stage_status NOT NULL DEFAULT 'in_progress',
    total_questions integer NOT NULL DEFAULT 0 CHECK (total_questions >= 0),
    correct_count integer NOT NULL DEFAULT 0 CHECK (correct_count >= 0),
    accuracy_pct numeric(5,2) NOT NULL DEFAULT 0 CHECK (accuracy_pct >= 0 AND accuracy_pct <= 100),
    started_at timestamptz NOT NULL DEFAULT now(),
    submitted_at timestamptz,
    UNIQUE (attempt_id, stage_code),
    UNIQUE (attempt_id, stage_order)
);

CREATE INDEX idx_jlpt_placement_stage_attempts_attempt
    ON public.jlpt_placement_stage_attempts (attempt_id, stage_order ASC);

-- Per-question answers inside a placement attempt
CREATE TABLE public.jlpt_placement_answers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    attempt_id uuid NOT NULL REFERENCES public.jlpt_placement_attempts(id) ON DELETE CASCADE,
    stage_attempt_id uuid NOT NULL REFERENCES public.jlpt_placement_stage_attempts(id) ON DELETE CASCADE,
    question_id uuid NOT NULL REFERENCES public.jlpt_questions(id) ON DELETE RESTRICT,
    selected_index smallint NOT NULL CHECK (selected_index >= 0 AND selected_index <= 3),
    is_correct boolean NOT NULL,
    answered_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (attempt_id, question_id)
);

CREATE INDEX idx_jlpt_placement_answers_stage
    ON public.jlpt_placement_answers (stage_attempt_id);
