ALTER TABLE public.users
    ADD COLUMN email_reminder_enabled boolean NOT NULL DEFAULT true,
    ADD COLUMN email_reminder_hour smallint NOT NULL DEFAULT 19 CHECK (email_reminder_hour BETWEEN 0 AND 23);

CREATE TABLE public.notification_logs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('daily_reminder')),
    local_day date NOT NULL,
    reason text NOT NULL,
    sent_at timestamptz NOT NULL DEFAULT now(),
    status text NOT NULL CHECK (status IN ('sent', 'failed')),
    error_message text,
    UNIQUE (user_id, kind, local_day)
);

CREATE INDEX idx_notification_logs_user_day
    ON public.notification_logs (user_id, local_day DESC);
