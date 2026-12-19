-- FTR.NAB.MEM-0004: initial memory plugin schema. The memory tables are moved
-- from nabu-core in the following migrations; this first migration keeps the
-- migration ledger working and reserves the schema.
-- +goose Up
CREATE TABLE plugin_meta (
  id boolean PRIMARY KEY DEFAULT true CHECK (id),
  created_at timestamptz NOT NULL DEFAULT now(),
  schema_version int NOT NULL DEFAULT 1
);
INSERT INTO plugin_meta (id) VALUES (true) ON CONFLICT DO NOTHING;

-- +goose Down
DROP TABLE plugin_meta;
