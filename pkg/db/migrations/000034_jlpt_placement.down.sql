-- Rollback Prioritas 3 Fase C: Placement Test

DROP TABLE IF EXISTS public.jlpt_placement_answers;
DROP TABLE IF EXISTS public.jlpt_placement_stage_attempts;
DROP TABLE IF EXISTS public.jlpt_placement_attempts;

ALTER TABLE public.users
    DROP COLUMN IF EXISTS placement_onboarding_dismissed_at,
    DROP COLUMN IF EXISTS placement_completed_at,
    DROP COLUMN IF EXISTS placement_level;

DROP INDEX IF EXISTS public.idx_jlpt_questions_placement_stage;
ALTER TABLE public.jlpt_questions
    DROP CONSTRAINT IF EXISTS chk_jlpt_questions_level_or_kana_placement;

DELETE FROM public.jlpt_questions WHERE level_id IS NULL;

ALTER TABLE public.jlpt_questions
    ALTER COLUMN level_id SET NOT NULL;

ALTER TABLE public.jlpt_questions
    DROP COLUMN IF EXISTS placement_stage;

DROP TYPE IF EXISTS public.jlpt_placement_stage_status;
DROP TYPE IF EXISTS public.jlpt_placement_status;
DROP TYPE IF EXISTS public.jlpt_placement_stage;
