// Package migrate copies the memory tables from the core database to the
// plugin database with a ledger and a checksum check (FTR.NAB.MEM-0004 R3).
package migrate

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Tables in dependency order; every table is copied through its partitions by
// PostgreSQL itself.
var Tables = []string{
	"memories",
	"comm_settings",
	"comm_cursors",
	"comm_batches",
	"comm_batch_reads",
	"comm_notes",
	"comm_note_messages",
	"comm_note_tags",
	"comm_people",
	"comm_topics",
	"commitments",
	"comm_tombstones",
	"comm_skipped",
	"comm_usage",
	"comm_note_days",
	"comm_tag_days",
	"comm_pair_days",
	"comm_tag_removals",
	"comm_usage_days",
	"comm_usage_source_days",
	"comm_level_days",
	"comm_compact_state",
	"comm_meetings",
	"comm_note_vectors",
}

// Run copies the tables from source to target. It is resumable: a table whose
// source checksum matches the ledger is skipped; a partial copy is truncated
// before it is copied again. The caller stops the old writer before Run.
func Run(ctx context.Context, sourceDSN, targetDSN string) error {
	if sourceDSN == "" || targetDSN == "" {
		return fmt.Errorf("source and target database URLs are required")
	}
	src, err := pgx.Connect(ctx, sourceDSN)
	if err != nil {
		return fmt.Errorf("source: %w", err)
	}
	defer src.Close(ctx)
	// The source is read-only: the migration must never change the core database.
	if _, err := src.Exec(ctx, `SET default_transaction_read_only = on`); err != nil {
		return fmt.Errorf("source read-only: %w", err)
	}
	dst, err := pgx.Connect(ctx, targetDSN)
	if err != nil {
		return fmt.Errorf("target: %w", err)
	}
	defer dst.Close(ctx)
	for _, table := range Tables {
		if err := copyTable(ctx, src, dst, table); err != nil {
			return err
		}
	}
	return nil
}

func copyTable(ctx context.Context, src, dst *pgx.Conn, table string) error {
	exists, err := tableExists(ctx, src, table)
	if err != nil {
		return err
	}
	if !exists {
		slog.Info("migration: table absent in source, skipped", "table", table)
		return nil
	}
	cols, err := columns(ctx, src, table)
	if err != nil {
		return fmt.Errorf("%s columns: %w", table, err)
	}
	if len(cols) == 0 {
		slog.Info("migration: table has no columns, skipped", "table", table)
		return nil
	}
	colList := strings.Join(cols, ", ")
	sourceCount, sourceSum, err := checksum(ctx, src, table, "md5(t::text)")
	if err != nil {
		return fmt.Errorf("%s source checksum: %w", table, err)
	}
	var ledgerRows int64
	var ledgerSum string
	err = dst.QueryRow(ctx, `SELECT rows, checksum FROM memory_migration_ledger WHERE table_name=$1`, table).Scan(&ledgerRows, &ledgerSum)
	if err == nil && ledgerRows == sourceCount && ledgerSum == sourceSum {
		// The ledger is not trusted blindly: the target is checked too, so a
		// changed or truncated target is repaired by the next migration run.
		targetCount, targetSum, terr := checksum(ctx, dst, table, "md5(t::text)")
		if terr == nil && targetCount == sourceCount && targetSum == sourceSum {
			slog.Info("migration: already migrated", "table", table, "rows", sourceCount)
			return nil
		}
		slog.Warn("migration: target mismatch, copying again", "table", table)
	}
	if _, err := dst.Exec(ctx, `TRUNCATE TABLE `+pgx.Identifier{table}.Sanitize()+` CASCADE`); err != nil {
		return fmt.Errorf("%s truncate: %w", table, err)
	}
	// Copy through the PostgreSQL COPY protocol in text format.
	pr, pw := io.Pipe()
	copyErr := make(chan error, 1)
	go func() {
		defer pw.Close()
		_, err := src.PgConn().CopyTo(ctx, pw, fmt.Sprintf("COPY (SELECT %s FROM %s) TO STDOUT", colList, table))
		copyErr <- err
	}()
	_, err = dst.PgConn().CopyFrom(ctx, pr, fmt.Sprintf("COPY %s (%s) FROM STDIN", table, colList))
	_ = pr.Close()
	srcErr := <-copyErr
	if err != nil {
		return fmt.Errorf("%s copy into target: %w", table, err)
	}
	if srcErr != nil {
		return fmt.Errorf("%s copy from source: %w", table, srcErr)
	}
	targetCount, targetSum, err := checksum(ctx, dst, table, "md5(t::text)")
	if err != nil {
		return fmt.Errorf("%s target checksum: %w", table, err)
	}
	if targetCount != sourceCount || targetSum != sourceSum {
		return fmt.Errorf("%s checksum mismatch: source %d/%s, target %d/%s", table, sourceCount, sourceSum, targetCount, targetSum)
	}
	if _, err := dst.Exec(ctx, `INSERT INTO memory_migration_ledger (table_name, rows, checksum) VALUES ($1,$2,$3)
		ON CONFLICT (table_name) DO UPDATE SET rows=EXCLUDED.rows, checksum=EXCLUDED.checksum, migrated_at=now()`, table, targetCount, targetSum); err != nil {
		return fmt.Errorf("%s ledger: %w", table, err)
	}
	slog.Info("migration: table copied", "table", table, "rows", targetCount)
	return nil
}

func tableExists(ctx context.Context, c *pgx.Conn, table string) (bool, error) {
	var ok bool
	err := c.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&ok)
	return ok, err
}

func columns(ctx context.Context, c *pgx.Conn, table string) ([]string, error) {
	rows, err := c.Query(ctx, `SELECT column_name FROM information_schema.columns
		WHERE table_schema='public' AND table_name=$1 AND is_generated='NEVER' ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			return nil, err
		}
		out = append(out, pgx.Identifier{col}.Sanitize())
	}
	return out, rows.Err()
}

func checksum(ctx context.Context, c *pgx.Conn, table, expr string) (int64, string, error) {
	var count int64
	var sum string
	err := c.QueryRow(ctx, fmt.Sprintf(`SELECT count(*), COALESCE(md5(string_agg(md5(%s), '' ORDER BY md5(%s))), '') FROM %s t`, expr, expr, table)).Scan(&count, &sum)
	return count, sum, err
}

var _ = time.Now
