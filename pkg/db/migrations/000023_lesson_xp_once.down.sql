DELETE FROM public.activity_events
WHERE kind = 'lesson_complete'
  AND xp = 0
  AND ref_id IS NOT NULL
  AND idempotency_key = 'lesson_complete:' || ref_id::text;

DROP INDEX IF EXISTS public.idx_activity_events_user_kind_ref;
