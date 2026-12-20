# nabu-plugin-memory

The memory plugin of Nabu (FTR.NAB.MEM-0004): the domain service, its PostgreSQL database and its Module Federation UI.

Implemented in this repository:

- manifest, health, signed core JWT authentication and static UI entry;
- long-term memory facts (`/memories`, MCP `memory_save`, `memory_search`, `memory_delete`);
- user MCP tools for communications after consent (`comm_search`, `commitment_list`, `commitment_update`, `commitment_create`);
- semantic note search by vectors from the core model gateway (falls back to words when embeddings are not configured);
- collector MCP tools in service scope (`comm_topic_find`, `comm_note_save`, `commitment_save`, `commitment_close`);
- communications notes, commitments, people, topics, graph, consent, memory tasks and settings;
- meetings upload with stored audio, list/card/audio playback/cancel/retry and confirmed meeting commitments (transcribed and summarized through core ASR/model gateway);
- communication usage statistics, plugin settings and collection intervals;
- scheduled job entry for `memory.collect` (executes collection in the plugin through the core source tool proxy and model gateway; `memory-collector` remains a visible service agent in core);
- user lifecycle events (`user.archived`, `user.restored`, `user.purged`) with data preservation on archive;
- database schema migrations and the idempotent `migrate-data` job with checksum ledger;
- `verify-data` mode that compares every source memory table with the plugin database and the migration ledger (the gate before removing the old core tables/routes and before enabling the plugin on a fresh cutover);
- memory tasks synchronised with the core `plugin_jobs` API (create/pause/update by task settings), with per-task last run status stored in `memory_task_runs` and shown on the memory tasks tab;
- `memory.embed` job that computes note vectors through the core model gateway (no provider keys in the plugin);
- `memory.digest` job that builds daily/weekly commitment digests and delivers them to the user main chat through the core message API;
- `memory.compact` job that compacts closed day notes into week notes through the core chat gateway, preserving messages, commitments, people and topics;
- `memory.cleanup` job that applies the note retention to active users (archived users keep data until `user.purged`);
- instance scheduling of `memory.compact`, `memory.embed` and `memory.cleanup` jobs in the core plugin scheduler;
- ICU collation `nabu_ci` for case- and `ё`-insensitive search and person keys, secret masking of collected texts and explicit source display names (VK WorkMail correspondents);
- React Module Federation remote served under `/plugins/memory/ui/`.

Checks: `go test ./...` (integration tests use `TEST_DATABASE_URL` with pgvector), and `cd web && npm ci && npm run lint && npm test && npm run build`.

## Data cutover of an old installation

An old installation that still keeps memory in the core database is migrated by the installer with
`NABU_PLUGIN_MIGRATE_DATA=true`: `bin/nabu-deploy` pauses the old memory tasks and the core `api` and
`worker`, and the chart hooks run `migrate-data` and `verify-data` before the core upgrade. The
checksum report of `verify-data` names every table (`verified`, `absent_in_source`,
`missing_in_target`, `not_in_ledger`, `target_mismatch`, `ledger_mismatch`) and a mismatch fails the
rollout while the old tables stay intact. Fresh installations and already migrated stands keep the
switch off.
