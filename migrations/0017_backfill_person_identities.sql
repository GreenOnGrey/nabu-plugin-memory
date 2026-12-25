-- FTR.NAB.MEM-0005: 0013 ran under FORCE RLS without maintenance mode and its
-- backfill saw no contacts. Fill identities from existing contacts again.
-- +goose Up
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
SELECT 1;
