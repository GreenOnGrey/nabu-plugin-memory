package plugin

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GreenOnGrey/nabu-plugin-memory/internal/migrate"
)

func TestMigrateDataCopiesTablesWithLedger(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("target migrate: %v", err)
	}
	pool := testPool(t, dsn)
	resetDB(t, pool)

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	adminURL := *u
	adminURL.Path = "/postgres"
	admin, err := pgx.Connect(ctx, adminURL.String())
	if err != nil {
		t.Fatalf("admin connect: %v", err)
	}
	defer admin.Close(ctx)
	sourceName := "nabu_source_" + uuid.NewString()[:8]
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+pgx.Identifier{sourceName}.Sanitize()); err != nil {
		t.Fatalf("create source db: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+pgx.Identifier{sourceName}.Sanitize()+` WITH (FORCE)`)
	})
	sourceURL := *u
	sourceURL.Path = "/" + sourceName
	src, err := pgx.Connect(ctx, sourceURL.String())
	if err != nil {
		t.Fatalf("source connect: %v", err)
	}
	defer src.Close(ctx)
	_, err = src.Exec(ctx, `
		CREATE TABLE memories (
			id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id uuid NOT NULL,
			text text NOT NULL,
			source text NOT NULL,
			pinned boolean NOT NULL DEFAULT false,
			conversation_id uuid,
			search_vector tsvector GENERATED ALWAYS AS (to_tsvector('simple'::regconfig, text)) STORED,
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE comm_settings (
			user_id uuid PRIMARY KEY,
			consent_at timestamptz,
			consent_version text,
			notes_count integer NOT NULL DEFAULT 0,
			updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE comm_people (
			id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id uuid NOT NULL,
			email text,
			name text,
			name_key text GENERATED ALWAYS AS ('source:' || upper(name)) STORED
		);
		CREATE TABLE scheduled_tasks (
			id uuid PRIMARY KEY, user_id uuid NOT NULL, title text NOT NULL DEFAULT '', instruction text NOT NULL DEFAULT '',
			schedule_kind text NOT NULL DEFAULT 'cron', run_at timestamptz, cron text, timezone text NOT NULL DEFAULT 'UTC',
			channel text NOT NULL DEFAULT 'web', status text NOT NULL DEFAULT 'active', pause_kind text, pause_reason text,
			settings jsonb NOT NULL DEFAULT '{}', next_run_at timestamptz, failures integer NOT NULL DEFAULT 0,
			created_at timestamptz NOT NULL DEFAULT now(), kind text NOT NULL DEFAULT 'agent'
		);
		CREATE TABLE settings (
			key text PRIMARY KEY,
			value jsonb NOT NULL,
			updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE task_runs (
			id uuid PRIMARY KEY, task_id uuid NOT NULL, scheduled_for timestamptz, status text NOT NULL,
			summary text, error_class text, error_text text, started_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz
		);
		INSERT INTO memories (id, user_id, text, source, pinned, created_at, updated_at)
		VALUES ('11111111-1111-1111-1111-111111111111','22222222-2222-2222-2222-222222222222','migrated fact','user',true,'2026-01-02T03:04:05Z','2026-01-02T03:04:05Z'),
		       ('33333333-3333-3333-3333-333333333333','22222222-2222-2222-2222-222222222222','second fact','user',false,'2026-01-03T03:04:05Z','2026-01-03T03:04:05Z');
		INSERT INTO comm_settings (user_id, consent_at, consent_version, notes_count)
		VALUES ('22222222-2222-2222-2222-222222222222','2026-01-01T00:00:00Z','1',7);
		INSERT INTO comm_people (user_id, email, name)
		VALUES ('22222222-2222-2222-2222-222222222222', 'test' || '@example.test','Иван');
		INSERT INTO scheduled_tasks (id, user_id, title, instruction, schedule_kind, cron, timezone, channel, status, pause_kind, pause_reason, settings, next_run_at, kind)
		VALUES ('44444444-4444-4444-4444-444444444444','22222222-2222-2222-2222-222222222222','Communications collection','','cron','0 * * * *','UTC','web','active',NULL,NULL,'{"interval":"4h"}','2026-01-04T00:00:00Z','memory_collect'),
		       ('66666666-6666-6666-6666-666666666666','22222222-2222-2222-2222-222222222222','Daily digest','','cron','0 9 * * *','UTC','web','paused','migration','memory plugin migration','{"time":"09:00"}','2026-01-04T09:00:00Z','memory_digest_day');
		INSERT INTO settings (key, value)
		VALUES ('comm', '{"enabled":true,"retentionMonths":6,"monthlyLimitUsd":10,"thinkingOff":"chat-template","model":{"connectionId":"5093b5c6-945b-4502-9f68-ecc03ad564ea","model":"deepseek-v4-flash"}}'),
		       ('memory_collect', '{"defaultInterval":"4h","availableIntervals":["1h","4h","1d"]}');
		INSERT INTO task_runs (id, task_id, scheduled_for, status, summary, started_at, finished_at)
		VALUES ('55555555-5555-5555-5555-555555555555','44444444-4444-4444-4444-444444444444','2026-01-03T00:00:00Z','succeeded','ok','2026-01-03T00:00:00Z','2026-01-03T00:01:00Z');
	`)
	if err != nil {
		t.Fatalf("seed source: %v", err)
	}
	if err := migrate.Run(ctx, sourceURL.String(), dsn); err != nil {
		t.Fatalf("first migrate.Run: %v", err)
	}
	var facts, settings, ledger int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM memories`).Scan(&facts); err != nil || facts != 2 {
		t.Fatalf("target memories: %d %v", facts, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM comm_settings`).Scan(&settings); err != nil || settings != 1 {
		t.Fatalf("target comm_settings: %d %v", settings, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM memory_migration_ledger WHERE table_name IN ('memories','comm_settings')`).Scan(&ledger); err != nil || ledger != 2 {
		t.Fatalf("ledger rows: %d %v", ledger, err)
	}
	var text string
	if err := pool.QueryRow(ctx, `SELECT text FROM memories WHERE id='11111111-1111-1111-1111-111111111111'`).Scan(&text); err != nil || text != "migrated fact" {
		t.Fatalf("copied row: %q %v", text, err)
	}
	reports, err := migrate.Verify(ctx, sourceURL.String(), dsn)
	if err != nil {
		t.Fatalf("Verify after migration: %v", err)
	}
	verified := map[string]migrate.TableReport{}
	for _, r := range reports {
		verified[r.Table] = r
	}
	if verified["memories"].Status != "verified" || verified["memories"].TargetRows != 2 || verified["memories"].SourceChecksum != verified["memories"].TargetChecksum {
		t.Fatalf("memories report: %+v", verified["memories"])
	}
	if verified["comm_settings"].Status != "verified" || verified["comm_settings"].TargetRows != 1 {
		t.Fatalf("comm_settings report: %+v", verified["comm_settings"])
	}
	if verified["comm_people"].Status != "verified" || verified["comm_people"].TargetRows != 1 || verified["comm_people"].SourceChecksum != verified["comm_people"].TargetChecksum {
		t.Fatalf("comm_people report with differing generated column: %+v", verified["comm_people"])
	}
	if verified["comm_meetings"].Status != "absent_in_source" {
		t.Fatalf("absent table report: %+v", verified["comm_meetings"])
	}
	if verified["scheduled_tasks"].Status != "verified" || verified["scheduled_tasks"].TargetRows != 2 {
		t.Fatalf("scheduled_tasks report: %+v", verified["scheduled_tasks"])
	}
	if verified["task_runs"].Status != "verified" || verified["task_runs"].TargetRows != 1 {
		t.Fatalf("task_runs report: %+v", verified["task_runs"])
	}
	var kind, status, title, interval, lastStatus string
	var enabled bool
	var nextAt bool
	if err := pool.QueryRow(ctx, `SELECT kind, enabled, status, title, settings->>'interval', next_run_at IS NOT NULL, last_run->>'status'
		FROM memory_tasks WHERE user_id='22222222-2222-2222-2222-222222222222'`).Scan(&kind, &enabled, &status, &title, &interval, &nextAt, &lastStatus); err != nil {
		t.Fatalf("migrated memory task: %v", err)
	}
	if kind != "collect" || !enabled || status != "active" || title != "Communications collection" || interval != "4h" || !nextAt || lastStatus != "succeeded" {
		t.Fatalf("migrated memory task: kind=%q enabled=%v status=%q title=%q interval=%q next=%v last=%q", kind, enabled, status, title, interval, nextAt, lastStatus)
	}
	var commSettings, intervals string
	if err := pool.QueryRow(ctx, `SELECT value::text FROM plugin_settings WHERE key='comm'`).Scan(&commSettings); err != nil || !strings.Contains(commSettings, `"thinkingOff": true`) || !strings.Contains(commSettings, `"retentionMonths": 6`) {
		t.Fatalf("migrated comm settings: %q %v", commSettings, err)
	}
	if err := pool.QueryRow(ctx, `SELECT value::text FROM plugin_settings WHERE key='memory_collect'`).Scan(&intervals); err != nil || !strings.Contains(intervals, `"defaultInterval": "4h"`) {
		t.Fatalf("migrated collect intervals: %q %v", intervals, err)
	}
	var taskRuns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM memory_task_runs`).Scan(&taskRuns); err != nil || taskRuns != 1 {
		t.Fatalf("migrated task runs: %d %v", taskRuns, err)
	}
	// Cutover tasks paused for migration become active again in the plugin.
	var digestStatus string
	var digestPause *string
	if err := pool.QueryRow(ctx, `SELECT status, pause_kind FROM memory_tasks WHERE user_id='22222222-2222-2222-2222-222222222222' AND kind='digest_day'`).Scan(&digestStatus, &digestPause); err != nil {
		t.Fatalf("migrated paused task: %v", err)
	}
	if digestStatus != "active" || digestPause != nil {
		t.Fatalf("migrated paused task: status=%q pause=%v", digestStatus, digestPause)
	}
	// A mismatch between source and target must fail verification.
	if _, err := pool.Exec(ctx, `UPDATE memories SET text='corrupted' WHERE id='11111111-1111-1111-1111-111111111111'`); err != nil {
		t.Fatal(err)
	}
	badReports, err := migrate.Verify(ctx, sourceURL.String(), dsn)
	if err == nil || !strings.Contains(err.Error(), "memories") {
		t.Fatalf("Verify with corrupted target: %v", err)
	}
	badStatus := ""
	for _, r := range badReports {
		if r.Table == "memories" {
			badStatus = r.Status
		}
	}
	if badStatus != "target_mismatch" {
		t.Fatalf("corrupted table status: %q", badStatus)
	}
	// Idempotent second run: ledger matches and no rows are duplicated.
	if err := migrate.Run(ctx, sourceURL.String(), dsn); err != nil {
		t.Fatalf("second migrate.Run: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM memories`).Scan(&facts); err != nil || facts != 2 {
		t.Fatalf("after second run: %d %v", facts, err)
	}
	// A target row changed after the copy is repaired by the next run (checksum mismatch).
	if _, err := pool.Exec(ctx, `UPDATE memories SET text='corrupted' WHERE id='11111111-1111-1111-1111-111111111111'`); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Run(ctx, sourceURL.String(), dsn); err != nil {
		t.Fatalf("repair migrate.Run: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT text FROM memories WHERE id='11111111-1111-1111-1111-111111111111'`).Scan(&text); err != nil || text != "migrated fact" {
		t.Fatalf("repaired row: %q %v", text, err)
	}
	// Source rows are never changed by the read-only migration.
	if err := src.QueryRow(ctx, `SELECT count(*) FROM memories`).Scan(&facts); err != nil || facts != 2 {
		t.Fatalf("source changed: %d %v", facts, err)
	}
}

func testPool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	p, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}
