# nabu-plugin-memory

The memory plugin of Nabu (FTR.NAB.MEM-0004): the domain service, its PostgreSQL database and its Module Federation UI.

Implemented in this repository:

- manifest, health, signed core JWT authentication and static UI entry;
- long-term memory facts (`/memories`, MCP `memory_save`, `memory_search`, `memory_delete`);
- communications notes, commitments, people, topics, graph, consent, memory tasks and settings;
- meetings list/card/cancel/retry and confirmed meeting commitments (audio upload awaits the plugin space gateway);
- communication usage statistics, plugin settings and collection intervals;
- scheduled job entry for `memory.collect` (calls core service agent `memory-collector` through `agent-runs`);
- user lifecycle events (`user.archived`, `user.restored`, `user.purged`) with data preservation on archive;
- database schema migrations and the idempotent `migrate-data` job with checksum ledger;
- React Module Federation remote served under `/plugins/memory/ui/`.

Checks: `go test ./...` (integration tests use `TEST_DATABASE_URL` with pgvector), and `cd web && npm ci && npm run lint && npm test && npm run build`.
