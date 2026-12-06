DELETE FROM public.srs_cards WHERE item_type = 'kanji';
DELETE FROM public.srs_enrollments WHERE source_type = 'kanji_set';

DROP TRIGGER IF EXISTS trg_kanji_cleanup_srs ON public.kanji;
DROP FUNCTION IF EXISTS public.cleanup_srs_on_kanji_delete();

DROP TABLE IF EXISTS public.kanji_examples;
DROP TABLE IF EXISTS public.kanji;
DROP TABLE IF EXISTS public.kanji_radicals;
