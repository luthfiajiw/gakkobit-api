CREATE TABLE ai_generation_logs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id uuid NOT NULL,
    feature text NOT NULL,
    operation text NOT NULL,
    model text NOT NULL,
    prompt_version text NOT NULL,
    requested_count integer NOT NULL,
    generated_count integer,
    valid_count integer,
    input_tokens integer,
    output_tokens integer,
    cost_microusd bigint NOT NULL,
    duration_ms bigint,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'success', 'partial', 'failed')),
    error_code text,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX ai_generation_logs_user_time_idx ON ai_generation_logs (user_id, created_at);
CREATE INDEX ai_generation_logs_time_idx ON ai_generation_logs (created_at);
