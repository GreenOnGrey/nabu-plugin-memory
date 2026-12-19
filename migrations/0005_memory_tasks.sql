-- FTR.NAB.MEM-0004: per-user memory tasks settings (collect, digest_day, digest_week)
-- and the installation intervals of collection.
-- +goose Up
CREATE TABLE memory_tasks (
  user_id    UUID NOT NULL,
  kind       TEXT NOT NULL CHECK (kind IN ('collect','digest_day','digest_week')),
  enabled    BOOLEAN NOT NULL DEFAULT false,
  settings   JSONB NOT NULL DEFAULT '{}'::jsonb,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, kind)
);
ALTER TABLE memory_tasks ENABLE ROW LEVEL SECURITY;
ALTER TABLE memory_tasks FORCE ROW LEVEL SECURITY;
CREATE POLICY comm_owner ON memory_tasks USING (
  user_id = nullif(current_setting('nabu.user_id', true), '')::uuid
  OR current_setting('nabu.maintenance', true) = 'on'
);

-- +goose Down
DROP TABLE memory_tasks;
