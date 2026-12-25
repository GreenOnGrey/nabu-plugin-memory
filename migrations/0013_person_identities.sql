-- FTR.NAB.MEM-0005: observed names and emails of contacts live in identities
-- so a merged contact keeps the addresses and names of both sides.
-- +goose Up
CREATE TABLE comm_person_identities (
  user_id    UUID NOT NULL,
  person_id  UUID NOT NULL REFERENCES comm_people(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('email', 'name')),
  value      TEXT NOT NULL,
  value_key  TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, person_id, kind, value_key)
);
CREATE INDEX comm_person_identities_lookup
  ON comm_person_identities (user_id, kind, value_key);
ALTER TABLE comm_person_identities ENABLE ROW LEVEL SECURITY;
ALTER TABLE comm_person_identities FORCE ROW LEVEL SECURITY;
CREATE POLICY comm_owner ON comm_person_identities USING (
  user_id = nullif(current_setting('nabu.user_id', true), '')::uuid
  OR current_setting('nabu.maintenance', true) = 'on'
);
-- The migration role is subject to FORCE RLS on comm_people; read existing
-- contacts in maintenance mode or the backfill silently sees no rows.
SELECT set_config('nabu.maintenance', 'on', true);
INSERT INTO comm_person_identities (user_id, person_id, kind, value, value_key)
SELECT user_id, id, 'email', btrim(email), lower(replace(btrim(email), 'ё', 'е'))
FROM comm_people
WHERE email IS NOT NULL AND btrim(email) <> ''
ON CONFLICT DO NOTHING;
INSERT INTO comm_person_identities (user_id, person_id, kind, value, value_key)
SELECT user_id, id, 'name', btrim(name), name_key
FROM comm_people
WHERE name IS NOT NULL AND btrim(name) <> '' AND name_key IS NOT NULL AND name_key <> ''
ON CONFLICT DO NOTHING;

-- +goose Down
DROP TABLE comm_person_identities;
