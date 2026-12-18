-- Prioritas 3 Fase A: Bank Soal JLPT & Simulasi Mock JLPT

CREATE TYPE public.jlpt_section AS ENUM (
    'moji_goi',
    'bunpou',
    'dokkai',
    'choukai'
);

CREATE TYPE public.jlpt_mondai_type AS ENUM (
    -- Moji-Goi (Vocabulary & Kanji)
    'kanji_yomi',
    'hyouki',
    'gokeisei',
    'bunmyaku_kitei',
    'iikae',
    'youhou',
    -- Bunpou (Grammar)
    'bunpou_keishiki',
    'narabekae',
    'bunshou_bunpou',
    -- Dokkai (Reading)
    'naiyou_rikai_tanbun',
    'naiyou_rikai_chuubun',
    'naiyou_rikai_choubun',
    'tougou_rikai_dokkai',
    'shuchou_rikai',
    'jouhou_kensaku',
    -- Choukai (Listening)
    'kadai_rikai',
    'point_rikai',
    'gaiyou_rikai',
    'hatsuwa_hyougen',
    'sokuji_outou',
    'tougou_rikai_choukai'
);

CREATE TYPE public.jlpt_question_usage AS ENUM (
    'mock',
    'placement'
);

CREATE TYPE public.jlpt_timed_session_code AS ENUM (
    'gengo_dokkai',
    'moji_goi',
    'bunpou_dokkai',
    'choukai'
);

CREATE TYPE public.jlpt_scored_section_code AS ENUM (
    'gengo',
    'dokkai',
    'gengo_dokkai',
    'choukai'
);

CREATE TYPE public.jlpt_attempt_status AS ENUM (
    'in_progress',
    'submitted',
    'expired'
);

CREATE TYPE public.jlpt_session_attempt_status AS ENUM (
    'not_started',
    'in_progress',
    'submitted',
    'expired'
);

-- Shared stimulus group (passage, infographic/image, or listening audio shared by multiple questions)
CREATE TABLE public.jlpt_stimulus_groups (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    level_id uuid NOT NULL REFERENCES public.levels(id) ON DELETE RESTRICT,
    section public.jlpt_section NOT NULL,
    title text NOT NULL CHECK (length(btrim(title)) > 0),
    content_html text NOT NULL DEFAULT '',
    image_media_id uuid REFERENCES public.listening_media(id) ON DELETE SET NULL,
    audio_media_id uuid REFERENCES public.listening_media(id) ON DELETE SET NULL,
    audio_script jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(audio_script) = 'array'),
    audio_script_hash text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_jlpt_stimulus_groups_level_section
    ON public.jlpt_stimulus_groups (level_id, section, created_at DESC);

-- Dedicated JLPT question bank (strictly separated between mock and placement via usage)
CREATE TABLE public.jlpt_questions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    level_id uuid NOT NULL REFERENCES public.levels(id) ON DELETE RESTRICT,
    section public.jlpt_section NOT NULL,
    mondai_type public.jlpt_mondai_type NOT NULL,
    usage public.jlpt_question_usage NOT NULL DEFAULT 'mock',
    stimulus_group_id uuid REFERENCES public.jlpt_stimulus_groups(id) ON DELETE SET NULL,
    prompt_text text NOT NULL CHECK (length(btrim(prompt_text)) > 0),
    prompt_html text NOT NULL DEFAULT '',
    narabekae_slots jsonb CHECK (narabekae_slots IS NULL OR jsonb_typeof(narabekae_slots) = 'object'),
    options jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(options) = 'array'),
    correct_index smallint NOT NULL CHECK (correct_index >= 0 AND correct_index <= 3),
    explanation_html text NOT NULL DEFAULT '',
    points_weight numeric(6,2) NOT NULL DEFAULT 1.00 CHECK (points_weight > 0),
    audio_media_id uuid REFERENCES public.listening_media(id) ON DELETE SET NULL,
    audio_script jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(audio_script) = 'array'),
    audio_script_hash text NOT NULL DEFAULT '',
    audio_pause_sec integer NOT NULL DEFAULT 10 CHECK (audio_pause_sec >= 0 AND audio_pause_sec <= 60),
    image_media_id uuid REFERENCES public.listening_media(id) ON DELETE SET NULL,
    grammar_point_id uuid REFERENCES public.grammar_points(id) ON DELETE SET NULL,
    kanji_id uuid REFERENCES public.kanji(id) ON DELETE SET NULL,
    kotoba_id uuid REFERENCES public.kotoba_vocabularies(id) ON DELETE SET NULL,
    is_active boolean NOT NULL DEFAULT true,
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (
        (mondai_type = 'sokuji_outou' AND jsonb_array_length(options) = 3 AND correct_index <= 2)
        OR (mondai_type <> 'sokuji_outou' AND jsonb_array_length(options) = 4)
    )
);

CREATE INDEX idx_jlpt_questions_filter
    ON public.jlpt_questions (level_id, section, mondai_type, usage, is_active);

CREATE INDEX idx_jlpt_questions_stimulus
    ON public.jlpt_questions (stimulus_group_id)
    WHERE stimulus_group_id IS NOT NULL;

-- Curated JLPT Mock Packages
CREATE TABLE public.jlpt_mock_packages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    level_id uuid NOT NULL REFERENCES public.levels(id) ON DELETE RESTRICT,
    code text NOT NULL UNIQUE CHECK (length(btrim(code)) > 0),
    title text NOT NULL CHECK (length(btrim(title)) > 0),
    description text NOT NULL DEFAULT '',
    order_index integer NOT NULL DEFAULT 0 CHECK (order_index >= 0),
    is_free_teaser boolean NOT NULL DEFAULT false,
    is_published boolean NOT NULL DEFAULT false,
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_jlpt_mock_packages_level_published_order
    ON public.jlpt_mock_packages (level_id, is_published, order_index, id);

-- Ordered timed sessions belonging to a mock package (distinct from scored sections)
CREATE TABLE public.jlpt_mock_package_sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id uuid NOT NULL REFERENCES public.jlpt_mock_packages(id) ON DELETE CASCADE,
    session_code public.jlpt_timed_session_code NOT NULL,
    title text NOT NULL CHECK (length(btrim(title)) > 0),
    order_index integer NOT NULL CHECK (order_index >= 0),
    duration_minutes integer NOT NULL CHECK (duration_minutes > 0),
    UNIQUE (package_id, session_code),
    UNIQUE (package_id, order_index)
);

-- Question assignment into a package timed session.
-- UNIQUE(question_id) enforces that one question belongs to at most ONE mock package.
CREATE TABLE public.jlpt_mock_package_questions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id uuid NOT NULL REFERENCES public.jlpt_mock_packages(id) ON DELETE CASCADE,
    package_session_id uuid NOT NULL REFERENCES public.jlpt_mock_package_sessions(id) ON DELETE CASCADE,
    question_id uuid NOT NULL REFERENCES public.jlpt_questions(id) ON DELETE RESTRICT,
    order_index integer NOT NULL CHECK (order_index >= 0),
    points_weight numeric(6,2) NOT NULL DEFAULT 1.00 CHECK (points_weight > 0),
    UNIQUE (question_id),
    UNIQUE (package_session_id, order_index)
);

CREATE INDEX idx_jlpt_mock_package_questions_package
    ON public.jlpt_mock_package_questions (package_id, package_session_id, order_index);

-- Enforce mock-only & same-level assignment on jlpt_mock_package_questions
CREATE OR REPLACE FUNCTION public.enforce_jlpt_mock_question_exclusivity()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    q_usage public.jlpt_question_usage;
    q_level uuid;
    p_level uuid;
    s_pkg uuid;
BEGIN
    SELECT usage, level_id INTO q_usage, q_level
    FROM public.jlpt_questions
    WHERE id = NEW.question_id;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'jlpt question % not found', NEW.question_id;
    END IF;

    IF q_usage <> 'mock' THEN
        RAISE EXCEPTION 'only questions with usage=mock can be assigned to a mock package';
    END IF;

    SELECT level_id INTO p_level
    FROM public.jlpt_mock_packages
    WHERE id = NEW.package_id;

    IF p_level IS NULL OR q_level <> p_level THEN
        RAISE EXCEPTION 'question level must match mock package level';
    END IF;

    SELECT package_id INTO s_pkg
    FROM public.jlpt_mock_package_sessions
    WHERE id = NEW.package_session_id;

    IF s_pkg IS NULL OR s_pkg <> NEW.package_id THEN
        RAISE EXCEPTION 'package_session_id must belong to package_id';
    END IF;

    RETURN NEW;
END;
$$;

CREATE TRIGGER trg_jlpt_mock_package_questions_exclusivity
BEFORE INSERT OR UPDATE ON public.jlpt_mock_package_questions
FOR EACH ROW
EXECUTE FUNCTION public.enforce_jlpt_mock_question_exclusivity();

-- Prevent changing usage/level/section on a question already assigned to a mock package
CREATE OR REPLACE FUNCTION public.prevent_assigned_jlpt_question_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF (NEW.usage <> OLD.usage OR NEW.level_id <> OLD.level_id OR NEW.section <> OLD.section) THEN
        IF EXISTS (SELECT 1 FROM public.jlpt_mock_package_questions WHERE question_id = OLD.id) THEN
            RAISE EXCEPTION 'cannot change usage, level, or section of a question assigned to a mock package';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER trg_jlpt_questions_prevent_assigned_mutation
BEFORE UPDATE ON public.jlpt_questions
FOR EACH ROW
EXECUTE FUNCTION public.prevent_assigned_jlpt_question_mutation();

-- Student Mock Attempts
CREATE TABLE public.jlpt_mock_attempts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    package_id uuid NOT NULL REFERENCES public.jlpt_mock_packages(id) ON DELETE RESTRICT,
    attempt_number integer NOT NULL CHECK (attempt_number >= 1),
    is_first_attempt boolean NOT NULL DEFAULT false,
    status public.jlpt_attempt_status NOT NULL DEFAULT 'in_progress',
    started_at timestamptz NOT NULL DEFAULT now(),
    resume_until timestamptz NOT NULL,
    submitted_at timestamptz,
    total_questions integer NOT NULL DEFAULT 0 CHECK (total_questions >= 0),
    correct_count integer NOT NULL DEFAULT 0 CHECK (correct_count >= 0),
    estimated_total_score integer NOT NULL DEFAULT 0 CHECK (estimated_total_score BETWEEN 0 AND 180),
    estimated_passed boolean NOT NULL DEFAULT false,
    section_scores jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(section_scores) = 'array'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, package_id, attempt_number)
);

CREATE INDEX idx_jlpt_mock_attempts_user_package
    ON public.jlpt_mock_attempts (user_id, package_id, created_at DESC);

CREATE INDEX idx_jlpt_mock_attempts_in_progress
    ON public.jlpt_mock_attempts (user_id, package_id)
    WHERE status = 'in_progress';

-- Per-timed-session state for an attempt (strict server-side timer & lock)
CREATE TABLE public.jlpt_mock_session_attempts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    attempt_id uuid NOT NULL REFERENCES public.jlpt_mock_attempts(id) ON DELETE CASCADE,
    package_session_id uuid NOT NULL REFERENCES public.jlpt_mock_package_sessions(id) ON DELETE RESTRICT,
    session_code public.jlpt_timed_session_code NOT NULL,
    order_index integer NOT NULL CHECK (order_index >= 0),
    duration_minutes integer NOT NULL CHECK (duration_minutes > 0),
    status public.jlpt_session_attempt_status NOT NULL DEFAULT 'not_started',
    started_at timestamptz,
    expires_at timestamptz,
    submitted_at timestamptz,
    UNIQUE (attempt_id, package_session_id),
    UNIQUE (attempt_id, order_index)
);

CREATE INDEX idx_jlpt_mock_session_attempts_attempt
    ON public.jlpt_mock_session_attempts (attempt_id, order_index);

-- Per-question answers for an attempt
CREATE TABLE public.jlpt_mock_answers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    attempt_id uuid NOT NULL REFERENCES public.jlpt_mock_attempts(id) ON DELETE CASCADE,
    session_attempt_id uuid NOT NULL REFERENCES public.jlpt_mock_session_attempts(id) ON DELETE CASCADE,
    question_id uuid NOT NULL REFERENCES public.jlpt_questions(id) ON DELETE RESTRICT,
    selected_index smallint NOT NULL CHECK (selected_index >= 0 AND selected_index <= 3),
    is_correct boolean NOT NULL,
    points_earned numeric(6,2) NOT NULL DEFAULT 0 CHECK (points_earned >= 0),
    points_possible numeric(6,2) NOT NULL DEFAULT 1 CHECK (points_possible > 0),
    answered_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (attempt_id, question_id)
);

CREATE INDEX idx_jlpt_mock_answers_session
    ON public.jlpt_mock_answers (session_attempt_id);

-- Expand activity_events.kind CHECK constraint to allow jlpt_mock_attempt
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
