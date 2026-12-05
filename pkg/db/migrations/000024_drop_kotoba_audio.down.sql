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
              c.conname IN ('kotoba_media_kind_check', 'kotoba_media_cover_format_check', 'kotoba_media_check')
              OR pg_get_constraintdef(c.oid) ILIKE '%cover%'
          )
    LOOP
        EXECUTE format('ALTER TABLE public.kotoba_media DROP CONSTRAINT IF EXISTS %I', constraint_name);
    END LOOP;
END $$;

ALTER TABLE public.kotoba_media
    ADD CONSTRAINT kotoba_media_kind_check CHECK (kind IN ('cover', 'audio')),
    ADD CONSTRAINT kotoba_media_check CHECK (
        (kind = 'cover' AND mime_type IN ('image/png', 'image/jpeg') AND size_bytes <= 2097152)
        OR (kind = 'audio' AND mime_type = 'audio/mpeg' AND size_bytes <= 1048576)
    );

ALTER TABLE public.kotoba_vocabularies
    ADD COLUMN IF NOT EXISTS audio_media_id uuid REFERENCES public.kotoba_media(id);

CREATE INDEX IF NOT EXISTS idx_kotoba_vocabularies_audio
    ON public.kotoba_vocabularies(audio_media_id);
