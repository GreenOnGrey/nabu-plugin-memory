-- FTR.NAB.MEM-0004 R3: preserve the memory tasks and their history moved from
-- the core scheduled_tasks/task_runs tables.
-- +goose Up
ALTER TABLE memory_tasks
  ADD COLUMN task_id UUID,
  ADD COLUMN title TEXT NOT NULL DEFAULT '',
  ADD COLUMN instruction TEXT NOT NULL DEFAULT '',
  ADD COLUMN schedule_kind TEXT,
  ADD COLUMN run_at TIMESTAMPTZ,
  ADD COLUMN cron TEXT,
  ADD COLUMN timezone TEXT NOT NULL DEFAULT 'UTC',
  ADD COLUMN channel TEXT NOT NULL DEFAULT 'web',
  ADD COLUMN status TEXT NOT NULL DEFAULT 'off',
  ADD COLUMN pause_kind TEXT,
  ADD COLUMN pause_reason TEXT,
  ADD COLUMN next_run_at TIMESTAMPTZ,
  ADD COLUMN failures INTEGER NOT NULL DEFAULT 0,
  ADD COLUMN last_run JSONB,
  ADD COLUMN created_at TIMESTAMPTZ;
UPDATE memory_tasks SET status = CASE WHEN enabled THEN 'active' ELSE 'off' END WHERE status = 'off';

CREATE TABLE memory_task_runs (
  id            UUID PRIMARY KEY,
  task_id       UUID NOT NULL,
  user_id       UUID NOT NULL,
  scheduled_for TIMESTAMPTZ,
  status        TEXT NOT NULL,
  summary       TEXT,
  error_class   TEXT,
  error_text    TEXT,
  started_at    TIMESTAMPTZ,
  finished_at   TIMESTAMPTZ
);
CREATE INDEX memory_task_runs_task ON memory_task_runs (task_id, started_at DESC);
ALTER TABLE memory_task_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE memory_task_runs FORCE ROW LEVEL SECURITY;
CREATE POLICY comm_owner ON memory_task_runs USING (
  user_id = nullif(current_setting('nabu.user_id', true), '')::uuid
  OR current_setting('nabu.maintenance', true) = 'on'
);

-- +goose Down
DROP TABLE memory_task_runs;
ALTER TABLE memory_tasks
  DROP COLUMN task_id, DROP COLUMN title, DROP COLUMN instruction, DROP COLUMN schedule_kind,
  DROP COLUMN run_at, DROP COLUMN cron, DROP COLUMN timezone, DROP COLUMN channel,
  DROP COLUMN status, DROP COLUMN pause_kind, DROP COLUMN pause_reason, DROP COLUMN next_run_at,
  DROP COLUMN failures, DROP COLUMN last_run, DROP COLUMN created_at;
