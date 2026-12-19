-- FTR.NAB.MEM-0004 R6: plugin-side user lifecycle state. Archiving and restoring
-- keep all memory data; only user.purged removes the rows of the user.
-- +goose Up
CREATE TABLE plugin_user_state (
  user_id     UUID PRIMARY KEY,
  archived_at TIMESTAMPTZ,
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE plugin_user_state ENABLE ROW LEVEL SECURITY;
ALTER TABLE plugin_user_state FORCE ROW LEVEL SECURITY;
CREATE POLICY comm_owner ON plugin_user_state USING (
  user_id = nullif(current_setting('nabu.user_id', true), '')::uuid
  OR current_setting('nabu.maintenance', true) = 'on'
);

-- +goose Down
DROP TABLE plugin_user_state;
