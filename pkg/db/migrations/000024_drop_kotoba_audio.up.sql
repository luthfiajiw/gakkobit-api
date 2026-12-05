DROP INDEX IF EXISTS public.idx_kotoba_vocabularies_audio;

ALTER TABLE public.kotoba_vocabularies
    DROP COLUMN IF EXISTS audio_media_id;

DELETE FROM public.kotoba_media
WHERE kind = 'audio';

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
          AND t.relname = 'kotoba_media'
          AND c.contype = 'c'
          AND (
              c.conname IN ('kotoba_media_kind_check', 'kotoba_media_cover_format_check')
              OR pg_get_constraintdef(c.oid) ILIKE '%audio%'
          )
    LOOP
        EXECUTE format('ALTER TABLE public.kotoba_media DROP CONSTRAINT IF EXISTS %I', constraint_name);
    END LOOP;
END $$;

ALTER TABLE public.kotoba_media
    ADD CONSTRAINT kotoba_media_kind_check CHECK (kind = 'cover'),
    ADD CONSTRAINT kotoba_media_cover_format_check CHECK (mime_type IN ('image/png', 'image/jpeg') AND size_bytes <= 2097152);
