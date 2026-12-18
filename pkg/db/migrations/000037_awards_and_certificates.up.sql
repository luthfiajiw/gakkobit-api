CREATE TABLE achievement_awards (
    user_id uuid REFERENCES users(id) ON DELETE CASCADE,
    code text NOT NULL,
    tier integer NOT NULL CHECK (tier BETWEEN 1 AND 4),
    earned_at timestamptz NOT NULL DEFAULT now(),
    seen boolean NOT NULL DEFAULT false,
    PRIMARY KEY(user_id,code,tier)
);
CREATE TABLE achievement_showcases (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    codes text[] NOT NULL CHECK(cardinality(codes) <= 3)
);
CREATE TABLE course_certificates (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    course_id uuid NOT NULL,
    certificate_code text UNIQUE NOT NULL,
    recipient_name text NOT NULL CHECK (char_length(recipient_name) BETWEEN 1 AND 120),
    course_title text NOT NULL,
    level_code text NOT NULL,
    assessment_passed boolean,
    completed_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    consent_at timestamptz NOT NULL DEFAULT now(),
    issued_at timestamptz,
    template_version smallint NOT NULL DEFAULT 1,
    status text NOT NULL CHECK (status IN ('generating','issued','failed','revoked','superseded')),
    pdf bytea,
    pdf_sha256 text,
    pdf_bucket text,
    pdf_path text,
    supersedes_id uuid REFERENCES course_certificates ON DELETE SET NULL,
    FOREIGN KEY(user_id,course_id) REFERENCES course_completions ON DELETE CASCADE
);
CREATE UNIQUE INDEX certificate_one_current ON course_certificates(user_id,course_id)
    WHERE status = 'issued' OR (status IN ('generating','failed') AND supersedes_id IS NULL);
CREATE UNIQUE INDEX certificate_one_replacement ON course_certificates(supersedes_id)
    WHERE status IN ('generating','failed');
CREATE INDEX certificates_pending ON course_certificates(created_at) WHERE status = 'generating';
CREATE TABLE certificate_corrections (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    certificate_id uuid NOT NULL REFERENCES course_certificates ON DELETE CASCADE,
    requested_name text NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected')),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX certificate_one_pending_correction ON certificate_corrections(certificate_id) WHERE status = 'pending';
CREATE TABLE certificate_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    certificate_id uuid NOT NULL REFERENCES course_certificates ON DELETE CASCADE,
    actor_id uuid REFERENCES users(id) ON DELETE SET NULL,
    action text NOT NULL,
    reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
