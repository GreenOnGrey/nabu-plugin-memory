-- FTR.NAB.MEM-0004: vectors have no fixed dimension (FTR.NAB.CMN-0003 tech decision 5):
-- changing the embeddings model must not require a schema change. The moved
-- schema used vector(1024); align it with the core's halfvec column.
-- +goose Up
ALTER TABLE comm_note_vectors ALTER COLUMN embedding TYPE halfvec USING embedding::halfvec;

-- +goose Down
ALTER TABLE comm_note_vectors ALTER COLUMN embedding TYPE vector(1024) USING embedding::vector(1024);
