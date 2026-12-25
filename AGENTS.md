## Backend module conventions & Idiomatic Go architecture rules

Follow [the backend module conventions](docs/backend-module-conventions.md) for
domain ownership, administrative route registration, and Go file naming.
Also **always read and follow [the Idiomatic Go architecture, transaction & concurrency rules](docs/golang-architecture-rules.md)** before writing, modifying, or reviewing any Go code in this repository.
Every Go file in `internal/<module>` starts with its module name. Main layers use
`[module]_[layer].go`; feature layers and helpers keep the module prefix, and tests
end with `_test.go`. Preserve each existing module's folder and layer structure.
Administrative handlers live in their owning domain; do not recreate a central
admin module or a dispatcher across domains.

## graphify

This project has a knowledge graph at graphify-out/ with god nodes, community structure, and cross-file relationships.

When the user types `/graphify`, use the installed graphify skill or instructions before doing anything else.

Rules:
- When graphify-out/graph.json exists, run `graphify query "<question>"` before your first grep, search or source-file read for a codebase question, and put this rule in every subagent prompt that explores code. Read raw files only for lines the graph or an earlier read already located. Use `graphify path "<A>" "<B>"` for relationships and `graphify explain "<concept>"` for focused concepts. These return a scoped subgraph, usually much smaller than GRAPH_REPORT.md or raw grep output.
- Dirty graphify-out/ files are expected after hooks or incremental updates; dirty graph files are not a reason to skip graphify. Only skip graphify if the task is about stale or incorrect graph output, or the user explicitly says not to use it.
- If graphify-out/wiki/index.md exists, use it for broad navigation instead of raw source browsing.
- Read graphify-out/GRAPH_REPORT.md only for broad architecture review or when query/path/explain do not surface enough context.
- After modifying code, run `graphify update .` to keep the graph current (AST-only, no API cost).
- A committed graphify-out/graph.json is rewritten whole on every build, so a large diff to it in a pull request is expected. Do not flag it as churn or suggest skipping the graph rebuild or its hooks.

## Multi-repo & swarm boundaries

- **Scope lock:** Only create or modify files within this repository (`gakkobit-api`). Never modify or create files in `../gakkobit-app` or the parent workspace root.
- **Local graph sync:** Run `graphify update .` inside `gakkobit-api` after modifying code so the backend knowledge graph stays current.
- **API contract handover:** Whenever creating or updating an endpoint, include a complete API contract summary in your final report so the frontend sub-agent (`gakkobit-app`) can consume it directly:
  - **Endpoint & Method:** e.g., `POST /api/v1/lessons/progress`
  - **Auth & Headers:** Required bearer token or custom headers
  - **Request Payload / Query Params:** JSON structure with exact field names, types, and required/optional markers
  - **Success Response (`200`/`201`):** Complete JSON example with exact field names and types
  - **Error Responses (`400`/`401`/`404`/`500`):** Error payload format and HTTP status codes
  - **Verification:** Confirmation that `go test` / build and `graphify update .` succeeded