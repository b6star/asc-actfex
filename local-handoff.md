# ACTFEX implementation handoff

## Implemented in this pass

### 1. Dedicated full graph read model + planner input

- Added a repeatable-read snapshot model (`db/graph_model.go`) that returns the
  current task's complete:
  - Asset Graph nodes (task-owned, task-linked, anchored, or CTF-referenced assets)
  - Exploration Graph nodes and edges (all states, isolated nodes, cycles, multi-edges)
  - Task-local CTF records (artifacts, attempts, evidence, facts, candidates, etc.)
  - Cross-graph edges: exploration anchors, CTF parent/asset/intent links, and
    derived asset relations (`root_domain`, `host`, `endpoint_of`)
- IDs are source-qualified (`asset:<id>`, `exploration:<id>`, `ctf:<id>`), and nodes
  and edges are sorted by stable keys. No recent-N, importance, count or token cap is
  applied in the snapshot.
- Each snapshot is read inside one `REPEATABLE READ, READ ONLY` transaction and returns
  task/revision/totals/reporting scope/instruction version together. A filtered node
  removes every relation touching it; a broken reference inside the allowed scope
  returns an incomplete-graph error and aborts normal planning before the model call.
- Planner (`agent/planner.go`) injects the full graph, every worker status row, all
  unreviewed structured reports, and the current persisted plan on every round and on
  the goal-decomposition path (`agent/goals.go`), separate from operator instructions
  inside the code-owned data envelope.

### 2. Summaries, legacy fallback, and sensitivity

- Added summary generation/redaction (`db/graph_summary.go`). New exploration nodes
  store `summary` and `summary_status` at write time; goal edits refresh the summary in
  the same update. Assets and CTF records generate deterministic summaries from approved
  structured fields.
- Legacy/empty summaries fall back in the order safe summary → safe title → missing.
  Missing/unsupported data stays present as a node instead of being dropped or replaced
  by raw JSON.
- Secret-like values (`password=...`, tokens, bearer headers, private keys, long hex)
  are redacted before storage/output; raw payload/detail/evidence/body fields are never
  copied into graph input.

### 3. Worker reports + atomic planner rounds

- Added `task_worker_reports`, `task_plans`, and `task_plan_reports` tables in
  `db/schema.sql`.
- `db/plan.go` provides idempotent report storage (`report_key` dedup), unreviewed
  report listing, worker status rows, per-task instruction versioning, and atomic
  current-plan save + report acknowledgement.
- The engine (`server/worker_reports.go`, `server/engine.go`) records a structured
  report when a worker settles, and an explicit `no_report` row when it stops without
  a result. Failed/stale rounds never acknowledge reports; stale instruction versions
  cannot overwrite the current plan; identical round retries return the existing plan.
- Plan rows retain decision text, linked report IDs, unresolved items, hold reasons,
  graph revision, node/edge counts, input byte size, estimated input tokens, provider
  input/output tokens, and error text.

### 4. Role separation / history

- Existing `ChatAgent` conversation history remains separate from task execution
  transcripts/activity; task Main Agent conversation remains segment-aware and
  compatible with existing session IDs. The Main Controller report relay is now the
  persisted report queue above, and graph writes continue to use the existing domain
  stores (shared validation + version/updated-at rules) rather than a duplicate graph DB.

### 5. Overview / Status Board / terminal

- `db/live_agents.go` now enriches agents with role, assigned work, last report, and
  last error. `/api/tasks/{id}/live-agents` also returns the latest planner round
  (graph revision, node/edge counts, estimated/provider tokens, status/error, unresolved
  and hold reasons).
- Status Board (`web/.../live-agents.tsx`) displays the round status strip and the new
  per-agent fields.
- Activity SSE now catches up from the DB on a slow-browser ticker and before delivering
  a newer live event after a gap, on top of existing `Last-Event-ID` reconnect and
  client-side `seq` dedup. Terminal capture keeps its run ID (`tool_use_id`), sequence
  (`seq`), immediate process output activities, chunk-boundary handling, and redaction.

## Data changes / recovery

- Existing data is not deleted or renumbered. Schema changes are idempotent:
  - `exploration_nodes`: adds `summary`, `summary_status` (defaults `''`)
  - New tables: `task_worker_reports`, `task_plans`, `task_plan_reports`
- Existing rows with empty summary columns are read with `fallback`/`missing` status.
- Re-running the server applies schema migrations automatically; old artifact/asset IDs
  are preserved. To roll back the new metadata tables manually, drop only the three new
  tables (this does not touch graph/asset/CTF/activity data).

## Verification

- `ARTEX_PG_DSN=... go test ./db ./agent -count=1` — passed.
- New tests:
  - `db/graph_model_test.go`: full snapshot structure, permission filtering, cycles,
    multi-edges, legacy summary fallback, redaction, stable revision, 301-task fixture
    with 1,200 facts and 5,001 edges (node set/edge multiset exact match).
  - `db/plan_test.go`: report dedup/redaction, unreviewed tracking, atomic ack,
    failed/stale plan preservation, idempotent retry, plan history.
  - `agent/planner_full_graph_test.go`: final planner request contains full graph,
    statuses, unreviewed reports; raw detail marker is absent; failed call preserves
    current plan and unreviewed report.
  - `agent/terminal_activity_test.go`: chunk joining, redaction, run identity.
- `go build ./cmd/artex ./server ./agent ./db ./internal/... ./llmrec` — passed.
- `web`: `tsc --noEmit` — passed.
- `go test ./server` has 3 pre-existing failures unrelated to this pass
  (`TestCoreTaskLifecyclePG`, `TestCreateTaskAcceptsTargetGate`,
  `TestTaskCredentialsFlow`) because the HTTP task creation test payloads omit the
  currently required `ctf_name`.

## Known limits

- Permission filtering is available on the read model (`AllowedAssetIDs` /
  `AllowedNodeIDs`); the local single-user planner passes all task-owned nodes.
- The existing compact `graph_overview` tool snapshot is still retained for tool
  compatibility, while the planner additionally receives the uncapped full graph.
- Graph persistence intentionally reuses existing asset/exploration/CTF stores; there is
  no separate replicated graph database.
