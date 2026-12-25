-- FTR.NAB.MEM-0005 R3: a per-person review is rebuilt in the background when
-- notes of the person change. Triggers only mark the row dirty, never call a model.
-- +goose Up
CREATE TABLE comm_person_reviews (
  user_id        UUID NOT NULL,
  person_id      UUID NOT NULL REFERENCES comm_people(id) ON DELETE CASCADE,
  summary        TEXT,
  status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'ready', 'failed')),
  requested_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at     TIMESTAMPTZ,
  finished_at    TIMESTAMPTZ,
  generated_at   TIMESTAMPTZ,
  attempts       SMALLINT NOT NULL DEFAULT 0,
  next_attempt_at TIMESTAMPTZ,
  error_text     TEXT,
  PRIMARY KEY (user_id, person_id)
);
CREATE INDEX comm_person_reviews_queue
  ON comm_person_reviews (status, next_attempt_at, requested_at)
  WHERE status IN ('pending', 'failed');
ALTER TABLE comm_person_reviews ENABLE ROW LEVEL SECURITY;
ALTER TABLE comm_person_reviews FORCE ROW LEVEL SECURITY;
CREATE POLICY comm_owner ON comm_person_reviews USING (
  user_id = nullif(current_setting('nabu.user_id', true), '')::uuid
  OR current_setting('nabu.maintenance', true) = 'on'
);

-- +goose StatementBegin
CREATE FUNCTION comm_person_review_request(p_user UUID, p_person UUID) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO comm_person_reviews (user_id, person_id, status, requested_at, attempts, next_attempt_at)
  VALUES (p_user, p_person, 'pending', now(), 0, now())
  ON CONFLICT (user_id, person_id) DO UPDATE SET
    requested_at = now(),
    status = CASE WHEN comm_person_reviews.status = 'running' THEN 'running' ELSE 'pending' END,
    attempts = CASE WHEN comm_person_reviews.status = 'running' THEN comm_person_reviews.attempts ELSE 0 END,
    next_attempt_at = now(),
    error_text = CASE WHEN comm_person_reviews.status = 'running' THEN comm_person_reviews.error_text ELSE NULL END;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION comm_person_review_tag() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF COALESCE(NEW.kind, OLD.kind) <> 'person' THEN
    RETURN NULL;
  END IF;
  PERFORM comm_person_review_request(COALESCE(NEW.user_id, OLD.user_id), COALESCE(NEW.tag_id, OLD.tag_id));
  RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION comm_person_review_note() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  v_person UUID;
BEGIN
  FOR v_person IN
    SELECT tag_id FROM comm_note_tags
    WHERE user_id = OLD.user_id AND note_id = OLD.id AND kind = 'person'
  LOOP
    PERFORM comm_person_review_request(OLD.user_id, v_person);
  END LOOP;
  RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER comm_note_tags_review_insert
  AFTER INSERT OR DELETE ON comm_note_tags
  FOR EACH ROW EXECUTE FUNCTION comm_person_review_tag();
CREATE TRIGGER comm_notes_review_update
  AFTER UPDATE OF title, summary, appended, user_edited OR DELETE ON comm_notes
  FOR EACH ROW EXECUTE FUNCTION comm_person_review_note();

-- +goose Down
DROP TRIGGER IF EXISTS comm_notes_review_update ON comm_notes;
DROP TRIGGER IF EXISTS comm_note_tags_review_insert ON comm_note_tags;
DROP FUNCTION IF EXISTS comm_person_review_note();
DROP FUNCTION IF EXISTS comm_person_review_tag();
DROP FUNCTION IF EXISTS comm_person_review_request(UUID, UUID);
DROP TABLE comm_person_reviews;
