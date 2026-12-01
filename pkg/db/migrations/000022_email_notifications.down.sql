DROP TABLE IF EXISTS public.notification_logs;

ALTER TABLE public.users
    DROP COLUMN IF EXISTS email_reminder_hour,
    DROP COLUMN IF EXISTS email_reminder_enabled;
