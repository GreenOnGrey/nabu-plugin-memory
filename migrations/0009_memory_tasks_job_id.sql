-- FTR.NAB.MEM-0004 R6: link a memory task to its scheduled job in the core
-- plugin_jobs table (created/updated through the plugin jobs API).
-- +goose Up
ALTER TABLE memory_tasks ADD COLUMN job_id UUID;

-- +goose Down
ALTER TABLE memory_tasks DROP COLUMN job_id;
