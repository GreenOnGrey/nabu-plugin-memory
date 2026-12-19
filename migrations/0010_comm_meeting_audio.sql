-- FTR.NAB.MEM-0004 / FTR.NAB.MEM-0003: meeting recordings live in the plugin
-- database until the recognition pipeline is moved; RLS keeps them per user.
-- +goose Up
CREATE TABLE comm_meeting_audio (
  user_id    UUID NOT NULL,
  meeting_id UUID NOT NULL,
  content    BYTEA NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, meeting_id)
);
ALTER TABLE comm_meeting_audio ENABLE ROW LEVEL SECURITY;
ALTER TABLE comm_meeting_audio FORCE ROW LEVEL SECURITY;
CREATE POLICY comm_owner ON comm_meeting_audio USING (
  user_id = nullif(current_setting('nabu.user_id', true), '')::uuid
  OR current_setting('nabu.maintenance', true) = 'on'
);

-- +goose Down
DROP TABLE comm_meeting_audio;
