DROP TABLE IF EXISTS public.streak_freeze_days;
DROP TABLE IF EXISTS public.user_streaks;
DROP TABLE IF EXISTS public.activity_events;
DROP TABLE IF EXISTS public.srs_review_logs;
DROP TABLE IF EXISTS public.srs_cards;
DROP TABLE IF EXISTS public.srs_topic_enrollments;

ALTER TABLE public.users
    DROP COLUMN IF EXISTS daily_xp_goal,
    DROP COLUMN IF EXISTS daily_new_limit,
    DROP COLUMN IF EXISTS timezone_manually_set,
    DROP COLUMN IF EXISTS timezone;
