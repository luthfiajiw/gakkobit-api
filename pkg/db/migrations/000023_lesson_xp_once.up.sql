CREATE INDEX IF NOT EXISTS idx_activity_events_user_kind_ref
    ON public.activity_events (user_id, kind, ref_id)
    WHERE ref_id IS NOT NULL;

-- Lock historical completed lessons as already claimed (0 XP, respects user timezone + 04:00 rollover)
INSERT INTO public.activity_events (id, user_id, kind, ref_id, xp, local_day, idempotency_key, created_at)
SELECT
    gen_random_uuid(),
    ulp.user_id,
    'lesson_complete',
    ulp.lesson_id,
    0,
    (
        (
            COALESCE(ulp.completed_at, ulp.updated_at, now())
            AT TIME ZONE COALESCE(
                (SELECT name FROM pg_timezone_names WHERE name = u.timezone),
                'Asia/Jakarta'
            )
        ) - interval '4 hours'
    )::date,
    'lesson_complete:' || ulp.lesson_id::text,
    COALESCE(ulp.completed_at, ulp.updated_at, now())
FROM public.user_lesson_progress ulp
JOIN public.users u ON u.id = ulp.user_id
WHERE ulp.status = 'completed'
  AND NOT EXISTS (
      SELECT 1
      FROM public.activity_events ae
      WHERE ae.user_id = ulp.user_id
        AND ae.kind = 'lesson_complete'
        AND ae.ref_id = ulp.lesson_id
  )
ON CONFLICT (user_id, idempotency_key) DO NOTHING;
