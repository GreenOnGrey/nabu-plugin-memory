-- FTR.NAB.MEM-0005 R5: fact search folds Russian and English word forms and
-- ranks results. The old search_vector stays until a later cleanup migration.
-- +goose Up
CREATE TEXT SEARCH CONFIGURATION public.memory_fts (COPY = pg_catalog.simple);
ALTER TEXT SEARCH CONFIGURATION public.memory_fts
  ALTER MAPPING FOR asciiword, asciihword, hword_asciipart WITH english_stem, simple;
ALTER TEXT SEARCH CONFIGURATION public.memory_fts
  ALTER MAPPING FOR word, hword, hword_part WITH russian_stem, simple;
ALTER TABLE memories ADD COLUMN search_fts tsvector
  GENERATED ALWAYS AS (to_tsvector('memory_fts', replace(replace(text, 'ё', 'е'), 'Ё', 'Е'))) STORED;
CREATE INDEX memories_search_fts ON memories USING gin (search_fts);

-- +goose Down
DROP INDEX IF EXISTS memories_search_fts;
ALTER TABLE memories DROP COLUMN IF EXISTS search_fts;
DROP TEXT SEARCH CONFIGURATION IF EXISTS public.memory_fts;
