// Package migrate copies the memory tables from the core database to the
// plugin database with a ledger and a checksum check (FTR.NAB.MEM-0004 R3).
package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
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
	// The comm tables have FORCE RLS; the migration sees all rows only as maintenance.
	if _, err := src.Exec(ctx, `SELECT set_config('nabu.maintenance', 'on', false)`); err != nil {
		return fmt.Errorf("source maintenance: %w", err)
	}
	dst, err := pgx.Connect(ctx, targetDSN)
	if err != nil {
		return fmt.Errorf("target: %w", err)
	}
	defer dst.Close(ctx)
	if _, err := dst.Exec(ctx, `SELECT set_config('nabu.maintenance', 'on', false)`); err != nil {
		return fmt.Errorf("target maintenance: %w", err)
	}
	for _, table := range Tables {
		if err := copyTable(ctx, src, dst, table); err != nil {
			return err
		}
	}
	if err := copyMemoryTasks(ctx, src, dst); err != nil {
		return err
	}
	if err := copyMemoryTaskRuns(ctx, src, dst); err != nil {
		return err
	}
	if err := copySettings(ctx, src, dst); err != nil {
		return err
	}
	return nil
}

// copySettings brings the instance settings of the old memory over to the
// plugin: the communications settings and the collection intervals
// (FTR.NAB.MEM-0004 R3). thinkingOff becomes the boolean switch of the plugin.
func copySettings(ctx context.Context, src, dst *pgx.Conn) error {
	exists, err := tableExistsAnywhere(ctx, src, "public", "settings")
	if err != nil || !exists {
		return err
	}
	rows, err := src.Query(ctx, `SELECT key, value FROM settings WHERE key IN ('comm', 'memory_collect')`)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return fmt.Errorf("settings scan: %w", err)
		}
		if key == "comm" {
			var cfg map[string]any
			if json.Unmarshal(raw, &cfg) == nil {
				if way, ok := cfg["thinkingOff"].(string); ok {
					cfg["thinkingOff"] = way != "" && way != "allow"
					if b, err := json.Marshal(cfg); err == nil {
						raw = b
					}
				}
			}
		}
		if _, err := dst.Exec(ctx, `INSERT INTO plugin_settings (key, value) VALUES ($1, $2::jsonb)
			ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, key, string(raw)); err != nil {
			return fmt.Errorf("settings %s: %w", key, err)
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	slog.Info("migration: instance settings copied", "rows", n)
	return nil
}

// TableReport is the result of comparing one source table with the plugin
// database and its migration ledger.
type TableReport struct {
	Table          string `json:"table"`
	Status         string `json:"status"` // verified | absent_in_source
	SourceRows     int64  `json:"sourceRows"`
	TargetRows     int64  `json:"targetRows"`
	SourceChecksum string `json:"sourceChecksum"`
	TargetChecksum string `json:"targetChecksum"`
	LedgerRows     int64  `json:"ledgerRows"`
	LedgerChecksum string `json:"ledgerChecksum"`
}

// Verify compares every table of the source (the frozen core backup) with the
// plugin database and the migration ledger. It is the gate before old tables
// are removed and before the plugin is enabled on a fresh cutover: every table
// present in the source must be in the ledger and match the target by row
// count and checksum. Tables absent in the source are reported as skipped.
func Verify(ctx context.Context, sourceDSN, targetDSN string) ([]TableReport, error) {
	if sourceDSN == "" || targetDSN == "" {
		return nil, fmt.Errorf("source and target database URLs are required")
	}
	src, err := pgx.Connect(ctx, sourceDSN)
	if err != nil {
		return nil, fmt.Errorf("source: %w", err)
	}
	defer src.Close(ctx)
	if _, err := src.Exec(ctx, `SET default_transaction_read_only = on`); err != nil {
		return nil, fmt.Errorf("source read-only: %w", err)
	}
	if _, err := src.Exec(ctx, `SELECT set_config('nabu.maintenance', 'on', false)`); err != nil {
		return nil, fmt.Errorf("source maintenance: %w", err)
	}
	dst, err := pgx.Connect(ctx, targetDSN)
	if err != nil {
		return nil, fmt.Errorf("target: %w", err)
	}
	defer dst.Close(ctx)
	if _, err := dst.Exec(ctx, `SELECT set_config('nabu.maintenance', 'on', false)`); err != nil {
		return nil, fmt.Errorf("target maintenance: %w", err)
	}
	reports := make([]TableReport, 0, len(Tables)+2)
	var problems []string
	for _, table := range Tables {
		exists, err := tableExists(ctx, src, table)
		if err != nil {
			return nil, err
		}
		if !exists {
			reports = append(reports, TableReport{Table: table, Status: "absent_in_source"})
			continue
		}
		r := TableReport{Table: table, Status: "verified"}
		cols, err := columns(ctx, src, table)
		if err != nil {
			return nil, fmt.Errorf("%s columns: %w", table, err)
		}
		if r.SourceRows, r.SourceChecksum, err = checksum(ctx, src, table, cols); err != nil {
			return nil, fmt.Errorf("%s source checksum: %w", table, err)
		}
		if r.TargetRows, r.TargetChecksum, err = checksum(ctx, dst, table, cols); err != nil {
			r.Status = "missing_in_target"
			problems = append(problems, fmt.Sprintf("%s: target checksum failed: %v", table, err))
			reports = append(reports, r)
			continue
		}
		err = dst.QueryRow(ctx, `SELECT rows, checksum FROM memory_migration_ledger WHERE table_name=$1`, table).Scan(&r.LedgerRows, &r.LedgerChecksum)
		if err == pgx.ErrNoRows {
			r.Status = "not_in_ledger"
			problems = append(problems, fmt.Sprintf("%s: no migration ledger row", table))
			reports = append(reports, r)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s ledger: %w", table, err)
		}
		if r.SourceRows != r.TargetRows || r.SourceChecksum != r.TargetChecksum {
			r.Status = "target_mismatch"
			problems = append(problems, fmt.Sprintf("%s: source %d/%s, target %d/%s", table, r.SourceRows, r.SourceChecksum, r.TargetRows, r.TargetChecksum))
		}
		if r.LedgerRows != r.SourceRows || r.LedgerChecksum != r.SourceChecksum {
			r.Status = "ledger_mismatch"
			problems = append(problems, fmt.Sprintf("%s: source %d/%s, ledger %d/%s", table, r.SourceRows, r.SourceChecksum, r.LedgerRows, r.LedgerChecksum))
		}
		reports = append(reports, r)
	}
	// Memory tasks and their runs are mapped from the core scheduled_tasks/task_runs.
	taskReports, taskProblems := verifyMemoryTasks(ctx, src, dst)
	reports = append(reports, taskReports...)
	problems = append(problems, taskProblems...)
	if len(problems) > 0 {
		return reports, fmt.Errorf("data verification failed: %s", strings.Join(problems, "; "))
	}
	return reports, nil
}

func tableExistsAnywhere(ctx context.Context, c *pgx.Conn, schema, table string) (bool, error) {
	var ok bool
	err := c.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, schema+"."+table).Scan(&ok)
	return ok, err
}

var memoryTaskKinds = map[string]string{
	"memory_collect":     "collect",
	"memory_digest_day":  "digest_day",
	"memory_digest_week": "digest_week",
}

func copyMemoryTasks(ctx context.Context, src, dst *pgx.Conn) error {
	exists, err := tableExistsAnywhere(ctx, src, "public", "scheduled_tasks")
	if err != nil {
		return err
	}
	if !exists {
		slog.Info("migration: scheduled_tasks absent in source, memory tasks skipped")
		return nil
	}
	rows, err := src.Query(ctx, `SELECT t.id, t.user_id, t.kind, t.title, t.instruction, t.schedule_kind, t.run_at,
		COALESCE(t.cron,''), t.timezone, t.channel, t.status, t.pause_kind, t.pause_reason, t.settings,
		t.next_run_at, t.failures, t.created_at,
		(SELECT jsonb_build_object('at', r.started_at, 'status', r.status, 'summary', r.summary, 'error', r.error_text)::text
		 FROM task_runs r WHERE r.task_id=t.id ORDER BY r.started_at DESC LIMIT 1)
		FROM scheduled_tasks t WHERE t.kind IN ('memory_collect','memory_digest_day','memory_digest_week')`)
	if err != nil {
		return fmt.Errorf("scheduled_tasks: %w", err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, uid uuid.UUID
		var kind, title, instruction, scheduleKind, cron, tz, channel, status string
		var pauseKind, pauseReason *string
		var runAt, nextRunAt, createdAt *time.Time
		var settings []byte
		var failures int
		var lastRun *string
		if err := rows.Scan(&id, &uid, &kind, &title, &instruction, &scheduleKind, &runAt, &cron, &tz, &channel,
			&status, &pauseKind, &pauseReason, &settings, &nextRunAt, &failures, &createdAt, &lastRun); err != nil {
			return fmt.Errorf("scheduled_tasks scan: %w", err)
		}
		short := memoryTaskKinds[kind]
		enabled := status == "active" || status == "paused"
		targetStatus := "off"
		if status == "active" || status == "paused" {
			targetStatus = status
		}
		// Cutover pauses the old core tasks with pause_kind=migration before the copy.
		// The plugin takes them over and runs them again; other pauses stay paused.
		if targetStatus == "paused" && pauseKind != nil && *pauseKind == "migration" {
			targetStatus = "active"
			pauseKind = nil
			pauseReason = nil
		}
		if _, err := dst.Exec(ctx, `INSERT INTO memory_tasks (user_id, kind, enabled, settings, task_id, title, instruction,
			schedule_kind, run_at, cron, timezone, channel, status, pause_kind, pause_reason, next_run_at, failures, last_run, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18::jsonb,$19)
			ON CONFLICT (user_id, kind) DO UPDATE SET enabled=EXCLUDED.enabled, settings=EXCLUDED.settings, task_id=EXCLUDED.task_id,
				title=EXCLUDED.title, instruction=EXCLUDED.instruction, schedule_kind=EXCLUDED.schedule_kind, run_at=EXCLUDED.run_at,
				cron=EXCLUDED.cron, timezone=EXCLUDED.timezone, channel=EXCLUDED.channel, status=EXCLUDED.status,
				pause_kind=EXCLUDED.pause_kind, pause_reason=EXCLUDED.pause_reason, next_run_at=EXCLUDED.next_run_at,
				failures=EXCLUDED.failures, last_run=EXCLUDED.last_run, created_at=EXCLUDED.created_at, updated_at=now()`,
			uid, short, enabled, settings, id, title, instruction, scheduleKind, runAt, cron, tz, channel,
			targetStatus, pauseKind, pauseReason, nextRunAt, failures, lastRun, createdAt); err != nil {
			return fmt.Errorf("memory_tasks upsert: %w", err)
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	slog.Info("migration: memory tasks copied", "rows", n)
	return nil
}

func copyMemoryTaskRuns(ctx context.Context, src, dst *pgx.Conn) error {
	exists, err := tableExistsAnywhere(ctx, src, "public", "task_runs")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	tasksExists, err := tableExistsAnywhere(ctx, src, "public", "scheduled_tasks")
	if err != nil || !tasksExists {
		return err
	}
	rows, err := src.Query(ctx, `SELECT r.id, r.task_id, t.user_id, r.scheduled_for, r.status, r.summary, r.error_class,
		r.error_text, r.started_at, r.finished_at
		FROM task_runs r JOIN scheduled_tasks t ON t.id=r.task_id
		WHERE t.kind IN ('memory_collect','memory_digest_day','memory_digest_week')`)
	if err != nil {
		return fmt.Errorf("task_runs: %w", err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, taskID, uid uuid.UUID
		var scheduledFor, startedAt, finishedAt *time.Time
		var status string
		var summary, errorClass, errorText *string
		if err := rows.Scan(&id, &taskID, &uid, &scheduledFor, &status, &summary, &errorClass, &errorText, &startedAt, &finishedAt); err != nil {
			return fmt.Errorf("task_runs scan: %w", err)
		}
		if _, err := dst.Exec(ctx, `INSERT INTO memory_task_runs (id, task_id, user_id, scheduled_for, status, summary, error_class, error_text, started_at, finished_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
			ON CONFLICT (id) DO UPDATE SET scheduled_for=EXCLUDED.scheduled_for, status=EXCLUDED.status, summary=EXCLUDED.summary,
				error_class=EXCLUDED.error_class, error_text=EXCLUDED.error_text, started_at=EXCLUDED.started_at, finished_at=EXCLUDED.finished_at`,
			id, taskID, uid, scheduledFor, status, summary, errorClass, errorText, startedAt, finishedAt); err != nil {
			return fmt.Errorf("memory_task_runs upsert: %w", err)
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	slog.Info("migration: memory task runs copied", "rows", n)
	return nil
}

func verifyMemoryTasks(ctx context.Context, src, dst *pgx.Conn) ([]TableReport, []string) {
	exists, err := tableExistsAnywhere(ctx, src, "public", "scheduled_tasks")
	if err != nil || !exists {
		return nil, nil
	}
	var sourceTasks, targetTasks, sourceRuns, targetRuns int64
	if err := src.QueryRow(ctx, `SELECT count(*) FROM scheduled_tasks WHERE kind IN ('memory_collect','memory_digest_day','memory_digest_week')`).Scan(&sourceTasks); err != nil {
		return nil, []string{"scheduled_tasks: " + err.Error()}
	}
	if err := dst.QueryRow(ctx, `SELECT count(*) FROM memory_tasks WHERE task_id IS NOT NULL`).Scan(&targetTasks); err != nil {
		return nil, []string{"memory_tasks: " + err.Error()}
	}
	taskReport := TableReport{Table: "scheduled_tasks", Status: "verified", SourceRows: sourceTasks, TargetRows: targetTasks}
	var problems []string
	if sourceTasks != targetTasks {
		taskReport.Status = "target_mismatch"
		problems = append(problems, fmt.Sprintf("scheduled_tasks: source %d, target %d", sourceTasks, targetTasks))
	}
	runsExists, _ := tableExistsAnywhere(ctx, src, "public", "task_runs")
	if runsExists {
		_ = src.QueryRow(ctx, `SELECT count(*) FROM task_runs r JOIN scheduled_tasks t ON t.id=r.task_id
			WHERE t.kind IN ('memory_collect','memory_digest_day','memory_digest_week')`).Scan(&sourceRuns)
		_ = dst.QueryRow(ctx, `SELECT count(*) FROM memory_task_runs`).Scan(&targetRuns)
	}
	runReport := TableReport{Table: "task_runs", Status: "verified", SourceRows: sourceRuns, TargetRows: targetRuns}
	if sourceRuns != targetRuns {
		runReport.Status = "target_mismatch"
		problems = append(problems, fmt.Sprintf("task_runs: source %d, target %d", sourceRuns, targetRuns))
	}
	return []TableReport{taskReport, runReport}, problems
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
	sourceCount, sourceSum, err := checksum(ctx, src, table, cols)
	if err != nil {
		return fmt.Errorf("%s source checksum: %w", table, err)
	}
	var ledgerRows int64
	var ledgerSum string
	err = dst.QueryRow(ctx, `SELECT rows, checksum FROM memory_migration_ledger WHERE table_name=$1`, table).Scan(&ledgerRows, &ledgerSum)
	if err == nil && ledgerRows == sourceCount && ledgerSum == sourceSum {
		// The ledger is not trusted blindly: the target is checked too, so a
		// changed or truncated target is repaired by the next migration run.
		targetCount, targetSum, terr := checksum(ctx, dst, table, cols)
		if terr == nil && targetCount == sourceCount && targetSum == sourceSum {
			slog.Info("migration: already migrated", "table", table, "rows", sourceCount)
			return nil
		}
		slog.Warn("migration: target mismatch, copying again", "table", table)
	}
	target := pgx.Identifier{"public", table}.Sanitize()
	if _, err := dst.Exec(ctx, `TRUNCATE TABLE `+target+` CASCADE`); err != nil {
		return fmt.Errorf("%s truncate: %w", table, err)
	}
	// The target tables have FORCE RLS: PostgreSQL refuses COPY FROM directly
	// into them even with nabu.maintenance=on. Copy through a temporary table
	// without RLS, then INSERT ... SELECT applies the maintenance policy.
	stage := pgx.Identifier{"pg_temp", "memory_migration_stage"}.Sanitize()
	if _, err := dst.Exec(ctx, `DROP TABLE IF EXISTS `+stage); err != nil {
		return fmt.Errorf("%s drop stage: %w", table, err)
	}
	if _, err := dst.Exec(ctx, `CREATE TEMP TABLE memory_migration_stage AS SELECT `+colList+` FROM `+target+` WITH NO DATA`); err != nil {
		return fmt.Errorf("%s create stage: %w", table, err)
	}
	// Copy through the PostgreSQL COPY protocol in text format.
	pr, pw := io.Pipe()
	copyErr := make(chan error, 1)
	go func() {
		defer pw.Close()
		_, err := src.PgConn().CopyTo(ctx, pw, fmt.Sprintf("COPY (SELECT %s FROM %s) TO STDOUT", colList, table))
		copyErr <- err
	}()
	_, err = dst.PgConn().CopyFrom(ctx, pr, fmt.Sprintf("COPY %s (%s) FROM STDIN", stage, colList))
	_ = pr.Close()
	srcErr := <-copyErr
	if err != nil {
		return fmt.Errorf("%s copy into stage: %w", table, err)
	}
	if srcErr != nil {
		return fmt.Errorf("%s copy from source: %w", table, srcErr)
	}
	if _, err := dst.Exec(ctx, `INSERT INTO `+target+` (`+colList+`) SELECT `+colList+` FROM `+stage); err != nil {
		return fmt.Errorf("%s insert from stage: %w", table, err)
	}
	if _, err := dst.Exec(ctx, `DROP TABLE `+stage); err != nil {
		return fmt.Errorf("%s drop stage: %w", table, err)
	}
	targetCount, targetSum, err := checksum(ctx, dst, table, cols)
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

// checksum hashes only the copied, non-generated columns: a generated column
// may be computed differently by the target schema (for example name_key with
// the ICU collation of the plugin) and must not fail the migration.
func checksum(ctx context.Context, c *pgx.Conn, table string, cols []string) (int64, string, error) {
	if len(cols) == 0 {
		return 0, "", fmt.Errorf("%s: no copied columns for checksum", table)
	}
	row := "ROW(" + strings.Join(cols, ", ") + ")::text"
	target := pgx.Identifier{"public", table}.Sanitize()
	var count int64
	var sum string
	err := c.QueryRow(ctx, fmt.Sprintf(`SELECT count(*), COALESCE(md5(string_agg(h, '' ORDER BY h)), '')
		FROM (SELECT md5(%s) AS h FROM %s) s`, row, target)).Scan(&count, &sum)
	return count, sum, err
}

var _ = time.Now
