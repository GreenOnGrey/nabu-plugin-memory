-- FTR.NAB.MEM-0004: ledger of the data migration from nabu-core to the plugin database.
-- +goose Up
CREATE TABLE memory_migration_ledger (
  table_name  TEXT PRIMARY KEY,
  rows        BIGINT NOT NULL,
  checksum    TEXT NOT NULL,
  migrated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE memory_migration_ledger;
