-- FTR.NAB.MEM-0005 R7, R8: a queued batch keeps the commitment switch value
-- from the moment it was prepared.
-- +goose Up
ALTER TABLE comm_batches
  ADD COLUMN collect_commitments BOOLEAN NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE comm_batches DROP COLUMN collect_commitments;
