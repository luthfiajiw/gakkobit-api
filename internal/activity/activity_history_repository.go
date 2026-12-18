package activity

// Keep all reads owner-scoped; source records are only used to check current link availability.
const historyScopeSQL = `
	WHERE user_id = $1
	  AND ($2 = '' OR kind = $2)
	  AND ($3::timestamptz IS NULL OR occurred_at >= $3)
	  AND ($4::timestamptz IS NULL OR occurred_at < $4)
	  AND created_at <= $7::timestamptz
	  AND ($11 = '' OR metadata->>'item_type' = $11)
`

const historyTimelineSQL = `
	WITH scoped AS NOT MATERIALIZED (
		SELECT *, (occurred_at AT TIME ZONE $6)::date AS local_date
		FROM learning_activity_logs
		` + historyScopeSQL + `
	), entries AS (
		SELECT origin || ':' || record_id::text AS id, kind, title, level, occurred_at, is_backfilled,
			metadata, source_id, record_id
		FROM scoped
		WHERE kind <> 'srs_reviewed' AND ($5 = '' OR strpos(lower(normalize(search_text)), lower($5)) > 0)
		UNION ALL
		SELECT 'srs:' || (metadata->>'item_type') || ':' || to_char(local_date, 'YYYY-MM-DD'),
			'srs_reviewed', CASE metadata->>'item_type'
				WHEN 'kotoba' THEN 'Review Kotoba' WHEN 'kanji' THEN 'Review Kanji' ELSE 'Review Bunpou' END,
			NULL, max(occurred_at), bool_and(is_backfilled),
			jsonb_build_object('item_type', metadata->>'item_type',
				'unique_cards', count(DISTINCT source_id), 'review_count', count(*),
				'unknown_card_reviews', count(*) FILTER (WHERE source_id IS NULL)),
			NULL, NULL
		FROM scoped WHERE kind = 'srs_reviewed'
		GROUP BY metadata->>'item_type', local_date
		HAVING $5 = '' OR bool_or(strpos(lower(normalize(search_text)), lower($5)) > 0)
	), page AS (
		SELECT * FROM entries
		WHERE $8::timestamptz IS NULL OR (occurred_at, id) < ($8, $9)
		ORDER BY occurred_at DESC, id DESC LIMIT $10
	)
	SELECT id, kind, title, level, occurred_at, is_backfilled, metadata,
		CASE
		WHEN kind = 'srs_reviewed' THEN jsonb_build_object('type', 'expand_reviews', 'target', metadata->>'item_type',
			'target_id', to_char(occurred_at AT TIME ZONE $6, 'YYYY-MM-DD'))
		WHEN kind = 'placement_completed' AND EXISTS (SELECT 1 FROM jlpt_placement_attempts a WHERE a.user_id = $1 AND a.id = record_id)
			THEN jsonb_build_object('type', 'view_result', 'target', 'placement', 'target_id', record_id)
		WHEN kind = 'jlpt_mock_completed' AND EXISTS (SELECT 1 FROM jlpt_mock_attempts a WHERE a.user_id = $1 AND a.id = record_id)
			THEN jsonb_build_object('type', 'view_result', 'target', 'jlpt_mock', 'target_id', record_id)
		WHEN kind = 'course_completed' AND EXISTS (
			SELECT 1 FROM courses c JOIN levels l ON l.id = c.level_id WHERE c.id = source_id AND c.is_published AND l.is_active)
			THEN jsonb_build_object('type', 'open_material', 'target', 'course', 'target_id', source_id)
		WHEN kind = 'lesson_completed' THEN (
			SELECT jsonb_build_object('type', 'open_material', 'target', 'lesson', 'target_id', ls.id, 'parent_id', c.id)
			FROM lessons ls JOIN modules m ON m.id = ls.module_id JOIN courses c ON c.id = m.course_id
			JOIN levels l ON l.id = c.level_id
			WHERE ls.id = source_id AND ls.is_published AND m.is_published AND c.is_published AND l.is_active)
		WHEN (kind = 'listening_submitted' OR (kind = 'speaking_assessed' AND metadata->>'source_type' = 'listening')) AND EXISTS (
			SELECT 1 FROM listening_sets s JOIN levels l ON l.id = s.level_id WHERE s.id = source_id AND s.is_published AND l.is_active)
			THEN jsonb_build_object('type', 'open_material', 'target', 'listening_set', 'target_id', source_id)
		WHEN (kind = 'reading_completed' OR (kind = 'speaking_assessed' AND metadata->>'source_type' = 'reading')) AND EXISTS (
			SELECT 1 FROM readings r JOIN levels l ON l.id = r.level_id WHERE r.id = source_id AND r.is_published AND l.is_active)
			THEN jsonb_build_object('type', 'open_material', 'target', 'reading', 'target_id', source_id)
		WHEN (kind = 'grammar_practiced' OR (kind = 'speaking_assessed' AND metadata->>'source_type' = 'grammar')) AND EXISTS (
			SELECT 1 FROM grammar_points g JOIN grammar_topics t ON t.id = g.topic_id JOIN levels l ON l.id = g.level_id
			WHERE g.id = source_id AND g.is_published AND t.is_published AND l.is_active)
			THEN jsonb_build_object('type', 'open_material', 'target', 'grammar_point', 'target_id', source_id)
		WHEN kind = 'speaking_assessed' AND metadata->>'source_type' = 'kotoba' AND EXISTS (
			SELECT 1 FROM kotoba_topics t JOIN levels l ON l.id = t.level_id WHERE t.id = source_id AND t.is_active AND t.is_visible AND l.is_active)
			THEN jsonb_build_object('type', 'open_material', 'target', 'kotoba_topic', 'target_id', source_id)
		WHEN kind = 'kanji_practiced' AND EXISTS (
			SELECT 1 FROM kanji k JOIN levels l ON l.id = k.level_id WHERE k.id = source_id AND k.is_published AND l.is_active)
			THEN jsonb_build_object('type', 'open_material', 'target', 'kanji', 'target_id', source_id)
		END AS action
	FROM page ORDER BY occurred_at DESC, id DESC
`

const historyReviewsSQL = `
	SELECT record_id::text, kind, title, level, occurred_at, is_backfilled,
		metadata || jsonb_build_object('is_match', $5 <> '' AND strpos(lower(normalize(search_text)), lower($5)) > 0),
		NULL::jsonb
	FROM learning_activity_logs
	` + historyScopeSQL + `
	  AND $6::text <> ''
	  AND ($8::timestamptz IS NULL OR (occurred_at, record_id::text) < ($8, $9))
	ORDER BY occurred_at DESC, record_id DESC LIMIT $10
`
