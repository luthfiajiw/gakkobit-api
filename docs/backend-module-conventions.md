# Backend module conventions

## Domain ownership

There is no `internal/admin` module. Administrative access is a handler concern:
each domain's `RegisterRoutes` registers its own user and administrative routes.
Administrative routes require both `AuthMiddleware()` and `RequireRole("Admin")`.
Register static paths such as `preview` and `reorder` before parameterized paths.

| Module | Ownership |
| --- | --- |
| `auth` | Authentication and the `/api/v1/admin/me` access check |
| `course` | Courses, learning modules, lessons, lesson content preview, levels, catalog, prerequisites, and module/lesson reorder |
| `question` | Question sets, questions, options, publication versions, attempts, writing snapshots, and kana stroke templates |
| `kotoba` | User and administrative Kotoba topics, vocabulary, media, and cleanup |
| `kanji` | User and administrative Kanji catalog, 214 Kangxi radicals, automatic Kotoba examples, and deterministic 20-kanji SRS sets |
| `grammar` | User and administrative Bunpou grammar topics, points, sanitized HTML notes, sentence-building examples, and SRS topic resolution |
| `reading` | User and administrative Dokkai passages, Kagome IPADIC auto-annotation with Kotoba glosses & token overrides, and comprehension questions |
| `listening` | User and administrative Choukai listening sets, SSML multi-voice Azure TTS hash-cached audio rendering, Supabase media uploads, and practice/simulation attempts |
| `speaking` | Pronunciation assessment quota/token issuance (reusing `speech`), best score recording without audio storage, and cross-module Shadowing deck aggregation |
| `srs` | Polymorphic FSRS review queue, enrollments (`kotoba_topic`, `kanji_set`, `grammar_topic`), review logs, and mastery stats |
| `activity` | Daily XP, streak/freeze evaluation, heatmap, idempotent practice completion (`/api/v1/practice/complete`), and cross-module learning progress summary (`/api/v1/activity/learning-progress`) |
| `notification` | Daily reminder worker and unsubscribe flows |
| `user` | User administration and roles |
| `speech` | Azure Speech STS token exchange (`POST /api/v1/speech/token`, lesson speech tokens, and shared `ExchangeToken` for `speaking`) |

Course composes the unfiltered administrative catalog through question's read-only
`CatalogReader`. It does not implement question-set management or dispatch writes
to another domain. Question must not import course. A catalog filtered by
`course_id` returns only that course's modules and lessons; `courses` and
`question_sets` remain empty arrays.

Preserve existing module structure: course models stay in `course/model`, and
other modules retain their existing model placement and handler/service/repository
patterns. Administrative capabilities extend the original domain service and
repository through their content interfaces, without introducing an admin facade.

New modules and refactored transactions use context-propagated `db.TxManager`
(`WithinTx` + `db.GetQuerier`, with `db.WithoutTx` for independent writes) as
documented in [golang-architecture-rules.md](golang-architecture-rules.md).
Legacy modules retain `db.WithTx` and `UseTx` during incremental migration.
Keep the attempt transaction implementation intact. Draft storage continues to
use `admin_drafts` and the resource keys `course`, `module`, `lesson`, and
`question_set`; URL changes do not require a database migration.

## Administrative pagination

Administrative listing endpoints (`/admin/users`, `/admin/levels`, `/admin/courses`, `/admin/modules`, `/admin/lessons`, `/admin/question-sets`, `/admin/templates`, `/admin/kotoba/topics`) support standardized pagination and search query parameters (`?page=&limit=&search=`). Handlers parse them using `utils.ParsePaginationParams(c)` from `nihon-no-hikari-api/pkg/utils` and pass them into domain services and repositories. Repositories apply `COUNT(*)` and `LIMIT ... OFFSET ...` using `params.Offset()`, returning records alongside `PaginationMeta`. Unpaginated requests default to returning all records with accurate total counts to preserve backward compatibility.

## Go file naming

Every Go file under an `internal/<module>` directory starts with that module's
name, including files in nested model directories and integration tests.

- Primary layers: `[module]_[layer].go`, such as `course_repository.go`,
  `kotoba_handler.go`, `kotoba_service.go`, and `kotoba_model.go`.
- Feature layers: `[module]_[feature]_[layer].go`, such as
  `course_content_repository.go` and `question_content_service.go`.
- Helpers retain their own responsibility after the module prefix, such as
  `kotoba_media.go`, `question_stroke_evaluator.go`, and
  `question_writing_snapshot.go`.
- Nested models use the same module prefix, such as
  `course/model/course_lesson_model.go` and
  `course/model/course_lesson_progress_model.go`.
- Tests append `_test.go` to the source name; contract, database, and integration
  suites also start with the module name, such as
  `course_content_handler_contract_test.go` and
  `question_content_database_test.go`.
- The shared test helper is `internal/testdb/testdb_helper.go`.

These naming rules cover all internal modules. Entry points under `cmd`,
infrastructure under `pkg` and `config`, SQL migrations, and generated files keep
their own conventions. Renaming files does not move their Go packages or change
the domain's code structure.

## Administrative endpoint migration

All paths below are relative to `/api/v1`. Old content routes have no aliases.

| Old path | New path | Handler module |
| --- | --- | --- |
| `/admin/content/course` | `/admin/courses` | course |
| `/admin/content/module` | `/admin/modules` | course |
| `/admin/content/lesson` | `/admin/lessons` | course |
| `/admin/content/question_set` | `/admin/question-sets` | question |
| `/admin/content/module/reorder` | `/admin/modules/reorder` | course |
| `/admin/content/lesson/reorder` | `/admin/lessons/reorder` | course |
| `/admin/lesson-content/preview` | `/admin/lessons/preview` | course |
| `/admin/templates` and its children | Unchanged | question |
| `/admin/catalog`, `/admin/levels` | Unchanged | course |
| `/admin/me` | Unchanged | auth |

For the four content collections, preserve `GET` list, `POST` create,
`GET /:id`, `PATCH /:id`, `DELETE /:id`, `POST /:id/publish`, and
`POST /:id/restore`. Only modules and lessons expose `POST /reorder`.
Templates preserve list/detail, preview, create, and metadata/geometry update.

Request and response JSON, validation messages, status codes, full-payload PATCH
semantics, HTML sanitization, and null/empty/omitted fields are unchanged.
Publishing question-set changes retains lineage and creates a new version as
before. Template edits do not alter snapshots belonging to existing attempts.

This change is backend-only. Frontend callers must migrate to the new content
URLs as a separate change before using the refactored backend. User-facing API
paths, Kotoba administrative paths, and user administration paths are unchanged.

## Verification and graphify

Run `go test ./...`, `go vet ./...`, and `go build ./...`. Generate Swagger using
`go generate ./cmd`. Database suites use isolated disposable databases and keep
the existing configuration names:

- `KANA_TEMPLATE_TEST_DATABASE_URL`: course content, question publication,
  template/snapshot, and Kotoba database suites using the shared test helper.
- `ADMIN_REORDER_TEST_DATABASE_URL`: course reorder database suite.

After code changes, run `graphify update .`. Record architecture and naming
decisions with graphify's `save-result` mechanism, and confirm queries locate the
current domain handlers and this naming convention. Source nodes for deleted Go
paths must be removed by the update; historical URL mappings remain in this doc.
