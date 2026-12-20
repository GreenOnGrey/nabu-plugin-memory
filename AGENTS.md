# AGENTS.md — nabu-plugin-memory

Guide for coding agents and developers working in this repository.

## Workspace

`nabu-plugin-memory` is the memory plugin of Nabu (FTR.NAB.MEM-0004): a separate service with its own PostgreSQL database and a Module Federation UI. It is checked out next to `nabu-core`, `nabu-web`, `nabu`, `installer` and `hammurapi-specs`.

- Read the specifications `hammurapi-specs/specs/NAB/PLG/FTR.NAB.PLG-0001/` and `hammurapi-specs/specs/NAB/MEM/FTR.NAB.MEM-0004/` before changing behaviour.
- The plugin must not import `internal` packages of `nabu-core`; its contract with the core is the plugin API (`/api/v1/plugins/memory/*`, signed tokens, MCP, jobs, lifecycle events, model/MCP gateway).
- The UI uses `@green-on-grey/ui-kit` and Module Federation name `nabu_plugin_memory`, exposing `./routes`; shared dependencies are the singletons listed in `nabu/docs/plugin-development.md`.
- English for code, comments, docs, CI, logs and messages.

## Stack and layout

Go 1.27, Postgres with pgvector and goose, chi; React 19, TypeScript, Vite, Module Federation, `@green-on-grey/ui-kit`. Node 24.

```text
cmd/nabu-plugin-memory/  serve | migrate | migrate-data | version
internal/plugin/         HTTP server, manifest, MCP and lifecycle endpoints
internal/migrate/        copy of the memory tables from nabu-core with checksum ledger
migrations/              goose migrations of the plugin database
web/                     React UI remote (Module Federation)
plugin.yaml              reference manifest
deploy/versions.env      DEPLOY_WORKFLOW_REF, CHART_VERSION
```

## Commands and checks

```sh
go test ./...
go build ./...
cd web && npm ci && npm run lint && npm test && npm run build
```

A change is ready when Go tests build, the UI builds and passes lint/tests, and image scanning does not find fixable HIGH/CRITICAL findings (Trivy, `.trivyignore.yaml` only with a reason and expiry).

## Rules

- The plugin database is owned by the plugin; core tables are never accessed at runtime. The only exception is the one-off `migrate-data` job, which reads the core database through a read-only role.
- User content tables keep RLS: every request runs as the application role in `AsUser`; maintenance uses the maintenance setting. Never bypass RLS in HTTP or MCP handlers.
- Do not delete user data on plugin disable or archive. Delete it only after the core lifecycle event `user.purged` (or a status check showing the account is purged).
- Migrations are expand-only: new files with the next number, every migration has a `Down`.
- Live plugin operations (gateway requests, tool calls, jobs, agent runs, admin actions) must reach the core unified audit; the core does it for requests/tools, the plugin reports its own events through the plugin API.
- Do not commit, tag or push unless asked: the maintainer reviews and releases by tags.

## Releases

A tag `vX.Y.Z` builds and scans the image, rolls it out to the stand through `nabu/.github/workflows/deploy-component.yml` (component `nabu-plugin-memory`), and opens a version PR in `installer`. `deploy/versions.env` pins `DEPLOY_WORKFLOW_REF` and `CHART_VERSION`; bump them by PR after a new tag of `nabu` or `installer`.
