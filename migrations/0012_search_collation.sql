-- FTR.NAB.MEM-0004 / FTR.NAB.CMN-0001 tech §12: search and name keys fold
-- letters of any language, not only ASCII. The stand database has locale C.
-- +goose Up
CREATE COLLATION IF NOT EXISTS nabu_ci (provider = icu, locale = 'ru');
DROP INDEX IF EXISTS comm_people_name_key;
ALTER TABLE comm_people DROP COLUMN name_key;
ALTER TABLE comm_people
  ADD COLUMN name_key text GENERATED ALWAYS AS (replace(lower(name COLLATE nabu_ci), 'ё', 'е')) STORED;
CREATE INDEX comm_people_name_key ON comm_people (user_id, name_key);

-- +goose Down
DROP INDEX IF EXISTS comm_people_name_key;
ALTER TABLE comm_people DROP COLUMN name_key;
ALTER TABLE comm_people
  ADD COLUMN name_key text GENERATED ALWAYS AS (lower(replace(name, 'ё', 'е'))) STORED;
CREATE INDEX comm_people_name_key ON comm_people (user_id, name_key);
DROP COLLATION IF EXISTS nabu_ci;
