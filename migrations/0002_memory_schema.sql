-- FTR.NAB.MEM-0004: memory schema moved from nabu-core (FTR.NAB.CMN-0003, FTR.NAB.MEM-0001–0003).
-- Generated from the schema of nabu-core at migration 0043; foreign keys to tables
-- owned by the core (users, catalog_items, conversations, task_runs) are replaced by
-- identifiers owned by the plugin API.
-- +goose Up
CREATE EXTENSION IF NOT EXISTS vector;
\restrict MT2MuiYegAKviC0jkCh91lagQUrepqyfoCngVj3mOzWPNrKfiYt6bABEkbpb6Ar


SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;
SET default_tablespace = '';
SET default_table_access_method = heap;
CREATE TABLE public.comm_batch_reads (
    batch_id uuid NOT NULL,
    user_id uuid NOT NULL,
    kind text NOT NULL,
    value text NOT NULL,
    thread_key text NOT NULL,
    CONSTRAINT comm_batch_reads_kind_check CHECK ((kind = ANY (ARRAY['message'::text, 'key'::text])))
);
ALTER TABLE ONLY public.comm_batch_reads FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_batches (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    task_run_id uuid,
    item_id uuid NOT NULL,
    source text NOT NULL,
    backfill boolean DEFAULT false NOT NULL,
    threads jsonb NOT NULL,
    notes integer DEFAULT 0 NOT NULL,
    messages integer DEFAULT 0 NOT NULL,
    error_class text,
    status text DEFAULT 'queued'::text NOT NULL,
    run_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    truncated jsonb,
    deadline_at timestamp with time zone,
    kind text DEFAULT 'collect'::text NOT NULL,
    subordinates text[] DEFAULT '{}'::text[] NOT NULL,
    CONSTRAINT comm_batches_kind_check CHECK ((kind = ANY (ARRAY['collect'::text, 'compact'::text]))),
    CONSTRAINT comm_batches_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'done'::text, 'failed'::text])))
);
ALTER TABLE ONLY public.comm_batches FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_compact_state (
    user_id uuid NOT NULL,
    last_at timestamp with time zone,
    last_night date,
    failed_nights integer DEFAULT 0 NOT NULL
);
CREATE TABLE public.comm_cursors (
    user_id uuid NOT NULL,
    item_id uuid NOT NULL,
    source text NOT NULL,
    cursor text NOT NULL,
    pending_cursor text,
    last_success_at timestamp with time zone
);
ALTER TABLE ONLY public.comm_cursors FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_level_days (
    user_id uuid NOT NULL,
    day date NOT NULL,
    level text NOT NULL,
    records integer NOT NULL
);
CREATE TABLE public.comm_meetings (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    priority smallint DEFAULT 10 NOT NULL,
    title text NOT NULL,
    meeting_at timestamp with time zone NOT NULL,
    duration_seconds integer,
    language text DEFAULT 'auto'::text NOT NULL,
    audio_path text NOT NULL,
    audio_mime text NOT NULL,
    audio_size bigint NOT NULL,
    engine text,
    model text,
    proposals jsonb DEFAULT '[]'::jsonb NOT NULL,
    note_id uuid,
    attempts smallint DEFAULT 0 NOT NULL,
    error_class text,
    error_text text,
    cost_usd numeric(12,4) DEFAULT 0 NOT NULL,
    queued_at timestamp with time zone DEFAULT now() NOT NULL,
    available_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    finished_at timestamp with time zone,
    transcript_path text,
    transcript_until timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    asr_job text,
    asr_job_at timestamp with time zone,
    CONSTRAINT comm_meetings_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'transcribing'::text, 'summarizing'::text, 'ready'::text, 'failed'::text, 'cancelled'::text])))
);
ALTER TABLE ONLY public.comm_meetings FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_note_days (
    user_id uuid NOT NULL,
    note_id uuid NOT NULL,
    day date NOT NULL
)
PARTITION BY HASH (user_id);
ALTER TABLE ONLY public.comm_note_days FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_note_messages (
    user_id uuid NOT NULL,
    note_id uuid NOT NULL,
    message_id text NOT NULL,
    author text,
    sent_at timestamp with time zone,
    title text,
    url text,
    key boolean DEFAULT false NOT NULL
)
PARTITION BY HASH (user_id);
ALTER TABLE ONLY public.comm_note_messages FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_note_tags (
    user_id uuid NOT NULL,
    note_id uuid NOT NULL,
    kind text NOT NULL,
    tag_id uuid NOT NULL,
    CONSTRAINT comm_note_tags_kind_check CHECK ((kind = ANY (ARRAY['person'::text, 'topic'::text])))
)
PARTITION BY HASH (user_id);
ALTER TABLE ONLY public.comm_note_tags FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_notes (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    item_id uuid NOT NULL,
    source text NOT NULL,
    thread_key text NOT NULL,
    day_key text DEFAULT ''::text NOT NULL,
    title text NOT NULL,
    summary text NOT NULL,
    appended jsonb DEFAULT '[]'::jsonb NOT NULL,
    user_edited boolean DEFAULT false NOT NULL,
    first_at timestamp with time zone NOT NULL,
    last_at timestamp with time zone NOT NULL,
    time_precision text DEFAULT 'minute'::text NOT NULL,
    message_count integer DEFAULT 0 NOT NULL,
    search_vector tsvector GENERATED ALWAYS AS (to_tsvector('simple'::regconfig, ((title || ' '::text) || summary))) STORED,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    level text DEFAULT 'day'::text NOT NULL,
    period_from date,
    period_to date,
    days integer DEFAULT 1 NOT NULL,
    chars_in integer DEFAULT 0 NOT NULL,
    compacted_from integer,
    compacted_at timestamp with time zone,
    CONSTRAINT comm_notes_level_check CHECK ((level = ANY (ARRAY['day'::text, 'week'::text, 'month'::text, 'thread'::text, 'meeting'::text]))),
    CONSTRAINT comm_notes_time_precision_check CHECK ((time_precision = ANY (ARRAY['minute'::text, 'day'::text])))
)
PARTITION BY HASH (user_id);
ALTER TABLE ONLY public.comm_notes FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_pair_days (
    user_id uuid NOT NULL,
    day date NOT NULL,
    source text NOT NULL,
    a uuid NOT NULL,
    b uuid NOT NULL
)
PARTITION BY HASH (user_id);
ALTER TABLE ONLY public.comm_pair_days FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_people (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    email text,
    name text,
    name_key text GENERATED ALWAYS AS (lower(replace(name, 'ё'::text, 'е'::text))) STORED
);
ALTER TABLE ONLY public.comm_people FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_settings (
    user_id uuid NOT NULL,
    consent_at timestamp with time zone,
    consent_version text,
    notes_count integer DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE public.comm_skipped (
    user_id uuid NOT NULL,
    item_id uuid NOT NULL,
    source text NOT NULL,
    thread_key text NOT NULL,
    day_key text DEFAULT ''::text NOT NULL,
    message_id text NOT NULL,
    seen_at timestamp with time zone DEFAULT now() NOT NULL
);
ALTER TABLE ONLY public.comm_skipped FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_tag_days (
    user_id uuid NOT NULL,
    day date NOT NULL,
    source text NOT NULL,
    kind text NOT NULL,
    tag_id uuid NOT NULL
)
PARTITION BY HASH (user_id);
ALTER TABLE ONLY public.comm_tag_days FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_tag_removals (
    user_id uuid NOT NULL,
    item_id uuid NOT NULL,
    source text NOT NULL,
    thread_key text NOT NULL,
    kind text NOT NULL,
    tag_id uuid NOT NULL
);
ALTER TABLE ONLY public.comm_tag_removals FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_tombstones (
    user_id uuid NOT NULL,
    item_id uuid NOT NULL,
    source text NOT NULL,
    thread_key text NOT NULL,
    day_key text DEFAULT ''::text NOT NULL,
    deleted_at timestamp with time zone DEFAULT now() NOT NULL
);
ALTER TABLE ONLY public.comm_tombstones FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_topics (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    name text NOT NULL,
    name_key text NOT NULL
);
ALTER TABLE ONLY public.comm_topics FORCE ROW LEVEL SECURITY;
CREATE TABLE public.comm_usage (
    user_id uuid NOT NULL,
    month date NOT NULL,
    runs integer DEFAULT 0 NOT NULL,
    cost_usd numeric(12,4) DEFAULT 0 NOT NULL,
    compact_cost_usd numeric(12,4) DEFAULT 0 NOT NULL
);
CREATE TABLE public.comm_usage_days (
    user_id uuid NOT NULL,
    day date NOT NULL,
    runs integer DEFAULT 0 NOT NULL,
    created integer DEFAULT 0 NOT NULL,
    cost_collect numeric(12,4) DEFAULT 0 NOT NULL,
    cost_compact numeric(12,4) DEFAULT 0 NOT NULL,
    chars_in bigint DEFAULT 0 NOT NULL,
    chars_out bigint DEFAULT 0 NOT NULL,
    compact_ok integer DEFAULT 0 NOT NULL,
    compact_failed integer DEFAULT 0 NOT NULL
);
CREATE TABLE public.comm_usage_source_days (
    user_id uuid NOT NULL,
    day date NOT NULL,
    item_id uuid NOT NULL,
    source text NOT NULL,
    messages integer DEFAULT 0 NOT NULL
);
CREATE TABLE public.commitments (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    note_id uuid,
    text text NOT NULL,
    direction text NOT NULL,
    person_id uuid,
    due date,
    state text DEFAULT 'open'::text NOT NULL,
    closed_by text,
    closed_at timestamp with time zone,
    basis_message_id text,
    close_basis_message_id text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    origin text DEFAULT 'collected'::text NOT NULL,
    conversation_id uuid,
    CONSTRAINT commitments_basis CHECK (((origin = 'chat'::text) OR (note_id IS NOT NULL))),
    CONSTRAINT commitments_closed_by_check CHECK ((closed_by = ANY (ARRAY['user'::text, 'agent'::text, 'collector'::text]))),
    CONSTRAINT commitments_direction_check CHECK ((direction = ANY (ARRAY['mine'::text, 'theirs'::text, 'subordinate'::text]))),
    CONSTRAINT commitments_origin_check CHECK ((origin = ANY (ARRAY['collected'::text, 'chat'::text, 'meeting'::text]))),
    CONSTRAINT commitments_state_check CHECK ((state = ANY (ARRAY['open'::text, 'done'::text, 'cancelled'::text])))
);
ALTER TABLE ONLY public.commitments FORCE ROW LEVEL SECURITY;
CREATE TABLE public.memories (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    text text NOT NULL,
    source text NOT NULL,
    pinned boolean DEFAULT false NOT NULL,
    conversation_id uuid,
    search_vector tsvector GENERATED ALWAYS AS (to_tsvector('simple'::regconfig, text)) STORED,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT memories_source_check CHECK ((source = ANY (ARRAY['agent'::text, 'user'::text])))
);
ALTER TABLE ONLY public.comm_batch_reads
    ADD CONSTRAINT comm_batch_reads_pkey PRIMARY KEY (batch_id, kind, value);
ALTER TABLE ONLY public.comm_batches
    ADD CONSTRAINT comm_batches_pkey PRIMARY KEY (id);
ALTER TABLE ONLY public.comm_compact_state
    ADD CONSTRAINT comm_compact_state_pkey PRIMARY KEY (user_id);
ALTER TABLE ONLY public.comm_cursors
    ADD CONSTRAINT comm_cursors_pkey PRIMARY KEY (user_id, item_id, source);
ALTER TABLE ONLY public.comm_level_days
    ADD CONSTRAINT comm_level_days_pkey PRIMARY KEY (user_id, day, level);
ALTER TABLE ONLY public.comm_meetings
    ADD CONSTRAINT comm_meetings_pkey PRIMARY KEY (id);
ALTER TABLE ONLY public.comm_note_days
    ADD CONSTRAINT comm_note_days_pkey PRIMARY KEY (user_id, note_id, day);
ALTER TABLE ONLY public.comm_note_messages
    ADD CONSTRAINT comm_note_messages_pkey PRIMARY KEY (user_id, note_id, message_id);
ALTER TABLE ONLY public.comm_note_tags
    ADD CONSTRAINT comm_note_tags_pkey PRIMARY KEY (user_id, note_id, kind, tag_id);
ALTER TABLE ONLY public.comm_notes
    ADD CONSTRAINT comm_notes_pkey PRIMARY KEY (user_id, id);
ALTER TABLE ONLY public.comm_notes
    ADD CONSTRAINT comm_notes_user_id_item_id_source_thread_key_day_key_key UNIQUE (user_id, item_id, source, thread_key, day_key);
ALTER TABLE ONLY public.comm_pair_days
    ADD CONSTRAINT comm_pair_days_pkey PRIMARY KEY (user_id, day, source, a, b);
ALTER TABLE ONLY public.comm_people
    ADD CONSTRAINT comm_people_pkey PRIMARY KEY (id);
ALTER TABLE ONLY public.comm_people
    ADD CONSTRAINT comm_people_user_id_email_key UNIQUE (user_id, email);
ALTER TABLE ONLY public.comm_settings
    ADD CONSTRAINT comm_settings_pkey PRIMARY KEY (user_id);
ALTER TABLE ONLY public.comm_skipped
    ADD CONSTRAINT comm_skipped_pkey PRIMARY KEY (user_id, item_id, source, thread_key, day_key, message_id);
ALTER TABLE ONLY public.comm_tag_days
    ADD CONSTRAINT comm_tag_days_pkey PRIMARY KEY (user_id, day, source, kind, tag_id);
ALTER TABLE ONLY public.comm_tag_removals
    ADD CONSTRAINT comm_tag_removals_pkey PRIMARY KEY (user_id, item_id, source, thread_key, kind, tag_id);
ALTER TABLE ONLY public.comm_tombstones
    ADD CONSTRAINT comm_tombstones_pkey PRIMARY KEY (user_id, item_id, source, thread_key, day_key);
ALTER TABLE ONLY public.comm_topics
    ADD CONSTRAINT comm_topics_pkey PRIMARY KEY (id);
ALTER TABLE ONLY public.comm_topics
    ADD CONSTRAINT comm_topics_user_id_name_key_key UNIQUE (user_id, name_key);
ALTER TABLE ONLY public.comm_usage_days
    ADD CONSTRAINT comm_usage_days_pkey PRIMARY KEY (user_id, day);
ALTER TABLE ONLY public.comm_usage
    ADD CONSTRAINT comm_usage_pkey PRIMARY KEY (user_id, month);
ALTER TABLE ONLY public.comm_usage_source_days
    ADD CONSTRAINT comm_usage_source_days_pkey PRIMARY KEY (user_id, day, item_id, source);
ALTER TABLE ONLY public.commitments
    ADD CONSTRAINT commitments_pkey PRIMARY KEY (id);
ALTER TABLE ONLY public.memories
    ADD CONSTRAINT memories_pkey PRIMARY KEY (id);
CREATE INDEX comm_batches_user_id_status_idx ON public.comm_batches USING btree (user_id, status);
CREATE INDEX comm_level_days_day ON public.comm_level_days USING btree (day);
CREATE INDEX comm_meetings_queue ON public.comm_meetings USING btree (status, priority DESC, queued_at);
CREATE INDEX comm_meetings_user ON public.comm_meetings USING btree (user_id, queued_at DESC);
CREATE INDEX comm_note_days_day ON ONLY public.comm_note_days USING btree (user_id, day);
CREATE INDEX comm_note_tags_tag ON ONLY public.comm_note_tags USING btree (user_id, kind, tag_id);
CREATE INDEX comm_notes_search ON ONLY public.comm_notes USING gin (search_vector);
CREATE INDEX comm_notes_recent ON ONLY public.comm_notes USING btree (user_id, last_at DESC, id DESC);
CREATE INDEX comm_notes_period ON ONLY public.comm_notes USING btree (user_id, level, period_to);
CREATE UNIQUE INDEX comm_people_email ON public.comm_people USING btree (user_id, email) WHERE (email IS NOT NULL);
CREATE INDEX comm_people_name_key ON public.comm_people USING btree (user_id, name_key);
CREATE INDEX comm_usage_days_day ON public.comm_usage_days USING btree (day);
CREATE INDEX commitments_chat ON public.commitments USING btree (user_id, created_at DESC) WHERE (note_id IS NULL);
CREATE INDEX commitments_due ON public.commitments USING btree (user_id, state, due);
CREATE INDEX commitments_note ON public.commitments USING btree (user_id, note_id);
CREATE INDEX memories_search_vector_idx ON public.memories USING gin (search_vector);
CREATE INDEX memories_user_id_updated_at_idx ON public.memories USING btree (user_id, updated_at DESC);
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p00_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p00_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p01_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p01_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p02_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p02_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p03_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p03_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p04_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p04_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p05_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p05_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p06_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p06_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p07_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p07_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p08_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p08_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p09_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p09_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p10_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p10_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p11_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p11_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p12_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p12_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p13_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p13_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p14_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p14_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p15_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p15_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p16_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p16_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p17_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p17_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p18_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p18_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p19_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p19_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p20_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p20_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p21_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p21_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p22_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p22_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p23_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p23_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p24_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p24_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p25_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p25_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p26_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p26_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p27_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p27_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p28_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p28_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p29_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p29_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p30_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p30_user_id_day_idx;
ALTER INDEX public.comm_note_days_pkey ATTACH PARTITION public.comm_note_days_p31_pkey;
ALTER INDEX public.comm_note_days_day ATTACH PARTITION public.comm_note_days_p31_user_id_day_idx;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p00_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p01_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p02_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p03_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p04_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p05_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p06_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p07_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p08_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p09_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p10_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p11_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p12_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p13_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p14_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p15_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p16_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p17_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p18_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p19_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p20_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p21_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p22_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p23_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p24_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p25_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p26_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p27_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p28_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p29_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p30_pkey;
ALTER INDEX public.comm_note_messages_pkey ATTACH PARTITION public.comm_note_messages_p31_pkey;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p00_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p00_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p01_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p01_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p02_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p02_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p03_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p03_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p04_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p04_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p05_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p05_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p06_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p06_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p07_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p07_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p08_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p08_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p09_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p09_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p10_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p10_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p11_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p11_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p12_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p12_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p13_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p13_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p14_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p14_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p15_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p15_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p16_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p16_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p17_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p17_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p18_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p18_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p19_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p19_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p20_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p20_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p21_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p21_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p22_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p22_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p23_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p23_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p24_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p24_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p25_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p25_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p26_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p26_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p27_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p27_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p28_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p28_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p29_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p29_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p30_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p30_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_note_tags_pkey ATTACH PARTITION public.comm_note_tags_p31_pkey;
ALTER INDEX public.comm_note_tags_tag ATTACH PARTITION public.comm_note_tags_p31_user_id_kind_tag_id_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p00_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p00_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p00_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p00_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p00_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p01_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p01_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p01_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p01_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p01_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p02_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p02_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p02_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p02_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p02_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p03_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p03_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p03_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p03_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p03_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p04_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p04_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p04_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p04_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p04_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p05_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p05_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p05_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p05_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p05_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p06_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p06_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p06_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p06_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p06_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p07_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p07_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p07_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p07_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p07_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p08_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p08_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p08_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p08_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p08_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p09_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p09_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p09_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p09_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p09_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p10_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p10_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p10_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p10_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p10_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p11_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p11_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p11_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p11_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p11_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p12_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p12_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p12_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p12_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p12_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p13_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p13_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p13_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p13_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p13_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p14_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p14_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p14_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p14_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p14_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p15_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p15_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p15_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p15_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p15_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p16_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p16_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p16_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p16_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p16_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p17_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p17_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p17_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p17_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p17_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p18_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p18_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p18_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p18_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p18_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p19_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p19_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p19_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p19_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p19_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p20_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p20_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p20_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p20_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p20_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p21_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p21_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p21_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p21_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p21_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p22_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p22_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p22_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p22_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p22_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p23_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p23_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p23_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p23_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p23_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p24_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p24_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p24_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p24_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p24_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p25_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p25_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p25_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p25_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p25_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p26_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p26_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p26_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p26_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p26_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p27_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p27_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p27_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p27_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p27_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p28_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p28_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p28_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p28_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p28_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p29_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p29_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p29_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p29_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p29_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p30_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p30_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p30_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p30_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p30_user_id_level_period_to_idx;
ALTER INDEX public.comm_notes_pkey ATTACH PARTITION public.comm_notes_p31_pkey;
ALTER INDEX public.comm_notes_search ATTACH PARTITION public.comm_notes_p31_search_vector_idx;
ALTER INDEX public.comm_notes_user_id_item_id_source_thread_key_day_key_key ATTACH PARTITION public.comm_notes_p31_user_id_item_id_source_thread_key_day_key_key;
ALTER INDEX public.comm_notes_recent ATTACH PARTITION public.comm_notes_p31_user_id_last_at_id_idx;
ALTER INDEX public.comm_notes_period ATTACH PARTITION public.comm_notes_p31_user_id_level_period_to_idx;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p00_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p01_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p02_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p03_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p04_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p05_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p06_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p07_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p08_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p09_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p10_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p11_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p12_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p13_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p14_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p15_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p16_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p17_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p18_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p19_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p20_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p21_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p22_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p23_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p24_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p25_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p26_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p27_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p28_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p29_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p30_pkey;
ALTER INDEX public.comm_pair_days_pkey ATTACH PARTITION public.comm_pair_days_p31_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p00_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p01_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p02_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p03_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p04_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p05_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p06_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p07_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p08_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p09_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p10_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p11_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p12_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p13_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p14_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p15_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p16_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p17_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p18_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p19_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p20_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p21_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p22_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p23_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p24_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p25_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p26_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p27_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p28_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p29_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p30_pkey;
ALTER INDEX public.comm_tag_days_pkey ATTACH PARTITION public.comm_tag_days_p31_pkey;
CREATE TRIGGER comm_notes_release_chat BEFORE DELETE ON public.comm_notes FOR EACH ROW EXECUTE FUNCTION public.comm_release_chat_commitments();
ALTER TABLE ONLY public.comm_batch_reads
    ADD CONSTRAINT comm_batch_reads_batch_id_fkey FOREIGN KEY (batch_id) REFERENCES public.comm_batches(id) ON DELETE CASCADE;
ALTER TABLE public.comm_note_days
    ADD CONSTRAINT comm_note_days_user_id_note_id_fkey FOREIGN KEY (user_id, note_id) REFERENCES public.comm_notes(user_id, id) ON DELETE CASCADE;
ALTER TABLE public.comm_note_messages
    ADD CONSTRAINT comm_note_messages_user_id_note_id_fkey FOREIGN KEY (user_id, note_id) REFERENCES public.comm_notes(user_id, id) ON DELETE CASCADE;
ALTER TABLE public.comm_note_tags
    ADD CONSTRAINT comm_note_tags_user_id_note_id_fkey FOREIGN KEY (user_id, note_id) REFERENCES public.comm_notes(user_id, id) ON DELETE CASCADE;
ALTER TABLE ONLY public.commitments
    ADD CONSTRAINT commitments_person_id_fkey FOREIGN KEY (person_id) REFERENCES public.comm_people(id) ON DELETE SET NULL;
ALTER TABLE ONLY public.commitments
    ADD CONSTRAINT commitments_user_id_note_id_fkey FOREIGN KEY (user_id, note_id) REFERENCES public.comm_notes(user_id, id) ON DELETE CASCADE;
ALTER TABLE public.comm_batch_reads ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_batches ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_cursors ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_meetings ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_note_days ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_note_messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_note_tags ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_notes ENABLE ROW LEVEL SECURITY;
-- +goose StatementBegin
DO $$
DECLARE
  t TEXT;
  i INT;
BEGIN
  FOREACH t IN ARRAY ARRAY['comm_note_days','comm_note_messages','comm_note_tags','comm_notes','comm_pair_days','comm_tag_days'] LOOP
    FOR i IN 0..31 LOOP
      EXECUTE format('CREATE TABLE IF NOT EXISTS %s_p%s PARTITION OF %I FOR VALUES WITH (MODULUS 32, REMAINDER %s)', t, lpad(i::text, 2, '0'), t, i);
    END LOOP;
  END LOOP;
END $$;
-- +goose StatementEnd
CREATE POLICY comm_owner ON public.comm_batch_reads USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_batches USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_cursors USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_meetings USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_note_days USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_note_messages USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_note_tags USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_notes USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_pair_days USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_people USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_skipped USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_tag_days USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_tag_removals USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_tombstones USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.comm_topics USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
CREATE POLICY comm_owner ON public.commitments USING (((user_id = (NULLIF(current_setting('nabu.user_id'::text, true), ''::text))::uuid) OR (current_setting('nabu.maintenance'::text, true) = 'on'::text)));
ALTER TABLE public.comm_pair_days ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_people ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_skipped ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_tag_days ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_tag_removals ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_tombstones ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.comm_topics ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.commitments ENABLE ROW LEVEL SECURITY;
\unrestrict MT2MuiYegAKviC0jkCh91lagQUrepqyfoCngVj3mOzWPNrKfiYt6bABEkbpb6Ar;
-- FTR.NAB.CMN-0003: vectors are created by the application when pgvector is available;
-- the plugin schema creates them eagerly in its own database.
CREATE TABLE IF NOT EXISTS comm_note_vectors (
  user_id    UUID NOT NULL,
  note_id    UUID NOT NULL,
  model      TEXT NOT NULL,
  embedding  VECTOR(1024),
  embedded_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, note_id),
  FOREIGN KEY (user_id, note_id) REFERENCES comm_notes (user_id, id) ON DELETE CASCADE
) PARTITION BY HASH (user_id);
-- +goose StatementBegin
DO $$
DECLARE i INT;
BEGIN
  FOR i IN 0..31 LOOP
    EXECUTE format('CREATE TABLE IF NOT EXISTS comm_note_vectors_p%s PARTITION OF comm_note_vectors FOR VALUES WITH (MODULUS 32, REMAINDER %s)', lpad(i::text, 2, '0'), i);
  END LOOP;
END $$;
-- +goose StatementEnd
ALTER TABLE comm_note_vectors ENABLE ROW LEVEL SECURITY;
ALTER TABLE comm_note_vectors FORCE ROW LEVEL SECURITY;
CREATE POLICY comm_owner ON comm_note_vectors USING (
  user_id = nullif(current_setting('nabu.user_id', true), '')::uuid
  OR current_setting('nabu.maintenance', true) = 'on'
);
-- +goose Down
DROP TABLE IF EXISTS memories CASCADE;
DROP TABLE IF EXISTS commitments CASCADE;
DROP TABLE IF EXISTS comm_usage_source_days CASCADE;
DROP TABLE IF EXISTS comm_usage_days CASCADE;
DROP TABLE IF EXISTS comm_usage CASCADE;
DROP TABLE IF EXISTS comm_topics CASCADE;
DROP TABLE IF EXISTS comm_tombstones CASCADE;
DROP TABLE IF EXISTS comm_tag_removals CASCADE;
DROP TABLE IF EXISTS comm_tag_days CASCADE;
DROP TABLE IF EXISTS comm_skipped CASCADE;
DROP TABLE IF EXISTS comm_settings CASCADE;
DROP TABLE IF EXISTS comm_people CASCADE;
DROP TABLE IF EXISTS comm_pair_days CASCADE;
DROP TABLE IF EXISTS comm_notes CASCADE;
DROP TABLE IF EXISTS comm_note_tags CASCADE;
DROP TABLE IF EXISTS comm_note_messages CASCADE;
DROP TABLE IF EXISTS comm_note_days CASCADE;
DROP TABLE IF EXISTS comm_meetings CASCADE;
DROP TABLE IF EXISTS comm_level_days CASCADE;
DROP TABLE IF EXISTS comm_cursors CASCADE;
DROP TABLE IF EXISTS comm_compact_state CASCADE;
DROP TABLE IF EXISTS comm_batches CASCADE;
DROP TABLE IF EXISTS comm_batch_reads CASCADE;
DROP TABLE IF EXISTS comm_note_vectors CASCADE;
