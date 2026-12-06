DELETE FROM public.srs_cards WHERE item_type = 'grammar';
DELETE FROM public.srs_enrollments WHERE source_type = 'grammar_topic';

DROP TRIGGER IF EXISTS trg_grammar_topics_cleanup_srs ON public.grammar_topics;
DROP FUNCTION IF EXISTS public.cleanup_srs_on_grammar_topic_delete();

DROP TRIGGER IF EXISTS trg_grammar_points_cleanup_srs ON public.grammar_points;
DROP FUNCTION IF EXISTS public.cleanup_srs_on_grammar_point_delete();

DROP TABLE IF EXISTS public.grammar_examples;
DROP TABLE IF EXISTS public.grammar_points;
DROP TABLE IF EXISTS public.grammar_topics;
