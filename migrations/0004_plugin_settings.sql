-- FTR.NAB.MEM-0004: settings of the memory plugin (instance level).
-- +goose Up
CREATE TABLE plugin_settings (
  key        TEXT PRIMARY KEY,
  value      JSONB NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE plugin_settings;
