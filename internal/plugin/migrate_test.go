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
		INSERT INTO memories (id, user_id, text, source, pinned, created_at, updated_at)
		VALUES ('11111111-1111-1111-1111-111111111111','22222222-2222-2222-2222-222222222222','migrated fact','user',true,'2026-01-02T03:04:05Z','2026-01-02T03:04:05Z'),
		       ('33333333-3333-3333-3333-333333333333','22222222-2222-2222-2222-222222222222','second fact','user',false,'2026-01-03T03:04:05Z','2026-01-03T03:04:05Z');
		INSERT INTO comm_settings (user_id, consent_at, consent_version, notes_count)
		VALUES ('22222222-2222-2222-2222-222222222222','2026-01-01T00:00:00Z','1',7);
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
	if verified["comm_meetings"].Status != "absent_in_source" {
		t.Fatalf("absent table report: %+v", verified["comm_meetings"])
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
