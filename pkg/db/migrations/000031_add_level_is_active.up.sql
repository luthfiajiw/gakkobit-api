ALTER TABLE public.levels
    ADD COLUMN is_active boolean NOT NULL DEFAULT true;

ALTER TABLE public.levels
    ALTER COLUMN is_active SET DEFAULT false;
