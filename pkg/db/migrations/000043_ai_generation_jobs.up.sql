CREATE TABLE ai_generation_jobs (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL,
    feature text NOT NULL,
    request jsonb NOT NULL,
    result jsonb,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'completed', 'failed')),
    error_code text,
    error_message text,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at timestamptz,
    finished_at timestamptz
);

CREATE INDEX ai_generation_jobs_user_time_idx ON ai_generation_jobs (user_id, created_at DESC);
CREATE INDEX ai_generation_jobs_queued_idx ON ai_generation_jobs (created_at, id) WHERE status = 'queued';
CREATE INDEX ai_generation_jobs_running_idx ON ai_generation_jobs (started_at) WHERE status = 'running';
