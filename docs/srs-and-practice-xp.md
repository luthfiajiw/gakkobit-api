# Polymorphic SRS and Practice XP (Prioritas 2 — Fase 0)

Migration `000025_polymorphic_srs_and_practice_xp` refactors SRS storage to be polymorphic across Japanese study modules (`vocabulary`, `kanji`, `grammar`) while keeping all existing Kotoba SRS routes and JSON contracts 100% backward compatible, and introduces idempotent daily practice XP via `POST /api/v1/practice/complete`.

## Database schema (`000025_polymorphic_srs_and_practice_xp`)

- **Enums**:
  - `srs_item_type`: `'vocabulary' | 'kanji' | 'grammar'`
  - `srs_source_type`: `'kotoba_topic' | 'kanji_set' | 'grammar_topic'`
- **`srs_cards`**:
  - Primary key `(user_id, item_type, item_id)` with `source_type` and `source_id`.
  - Existing Kotoba rows are backfilled with `item_type = 'vocabulary'`, `item_id = vocabulary_id`, `source_type = 'kotoba_topic'`, `source_id = topic_id`.
  - Indexes preserved/added: `idx_srs_cards_user_due` (`WHERE introduced_at IS NOT NULL`), `idx_srs_cards_user_new` (`WHERE introduced_at IS NULL`), `idx_srs_cards_user_source`, `idx_srs_cards_item`, and `idx_srs_cards_source`.
- **`srs_enrollments`** (replaces `srs_topic_enrollments`):
  - Primary key `(user_id, source_type, source_id)` with `enrolled_at`.
  - Backfilled from `srs_topic_enrollments` with `source_type = 'kotoba_topic'` and `source_id = topic_id`.
- **`srs_review_logs`**:
  - Stores `(item_type, item_id)` backfilled from `vocabulary_id` (`item_id` remains nullable to preserve pre-existing deleted-item logs).
  - Historical logs are preserved when source items are deleted.
- **Delete cleanup triggers**:
  - Because polymorphic columns cannot use direct foreign key `ON DELETE CASCADE`, `AFTER DELETE` triggers clean up SRS rows automatically:
    - `trg_kotoba_vocabularies_cleanup_srs`: deletes matching `srs_cards` where `item_type = 'vocabulary' AND item_id = OLD.id`.
    - `trg_kotoba_topics_cleanup_srs`: deletes matching `srs_cards` and `srs_enrollments` where `source_type = 'kotoba_topic' AND source_id = OLD.id`.
- **`activity_events.kind` CHECK constraint**:
  - Expanded to include `'kanji_practice'`, `'grammar_practice'`, `'reading_complete'`, `'listening_attempt'`, and `'speaking_practice'`.

## Endpoints

All routes require `Authorization: Bearer <access-token>`.

### `GET /api/v1/srs/session`

Backward compatible with existing Kotoba fields and adds polymorphic metadata to each card in `data.cards`:
- `item_type`: `"vocabulary" | "kanji" | "grammar"`
- `item_id`: UUID string (matches `vocabulary_id` for vocabulary cards)
- `source_type`: `"kotoba_topic" | "kanji_set" | "grammar_topic"`
- `source_id`: UUID string (matches `topic_id` for vocabulary cards)

### `POST /api/v1/srs/reviews`

Accepts both legacy vocabulary payloads and polymorphic payloads:
- Legacy: `{ "vocabulary_id": "<uuid>", "rating": 3, "duration_ms": 2400, "idempotency_key": "..." }` (`item_type` defaults to `"vocabulary"`).
- Polymorphic: `{ "item_type": "vocabulary", "item_id": "<uuid>", "rating": 3, "duration_ms": 2400, "idempotency_key": "..." }`.
- Response `data` includes `item_type`, `item_id`, and `vocabulary_id` alongside all existing scheduling and XP/streak fields.

### `POST /api/v1/srs/enrollments`

Generic polymorphic SRS enrollment endpoint gated by `LevelAccessChecker`:
- Request: `{ "source_type": "kotoba_topic" | "kanji_set" | "grammar_topic", "source_id": "<uuid>" }`
- `kotoba_topic`: idempotently enrolls the topic and returns `200 OK` with `source_type`, `source_id`, `enrolled`, `enrolled_at`, `total_cards`, `new_cards`, `learning_cards`, `review_cards`, `mastered_cards`, and `due_cards`.
- `kanji_set` / `grammar_topic`: returns `501 Not Implemented` until Fase 1 / Fase 2 land.
- Legacy `POST /api/v1/srs/topics/:id/enroll`, `GET /api/v1/srs/topics/:id/status`, and `DELETE /api/v1/srs/topics/:id` remain unchanged.

### `POST /api/v1/practice/complete`

Records client-evaluated practice completion with fixed **2 XP** per item per logical user day (using user timezone and 04:00 local rollover):
- Request: `{ "kind": "kanji_practice" | "grammar_practice" | "reading_complete" | "speaking_practice", "item_id": "<uuid>" }`
- Idempotency key: `<kind>:<item_id>:<local_day>`.
- First completion on a local day awards `xp_awarded: 2`, `recorded: true`, and updates daily XP & streak.
- Repeated calls for the same `(kind, item_id)` on the same local day succeed idempotently (`200 OK`) with `recorded: false` and `xp_awarded: 0`.
