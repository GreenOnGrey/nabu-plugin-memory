package plugin

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// refreshNotes recounts the days and the graph of the notes in one
// transaction (FTR.NAB.MEM-0001 R20, FTR.NAB.MEM-0004 R1).
func refreshNotes(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ids ...uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `SELECT comm_refresh_notes($1, $2)`, uid, ids)
	return err
}

func daysOfNotes(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ids ...uuid.UUID) ([]time.Time, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var days []time.Time
	err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(DISTINCT day), '{}') FROM comm_note_days WHERE user_id=$1 AND note_id=ANY($2)`, uid, ids).Scan(&days)
	return days, err
}

func refreshDays(ctx context.Context, tx pgx.Tx, uid uuid.UUID, days []time.Time) error {
	if len(days) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `SELECT comm_refresh_days($1, $2::date[])`, uid, days)
	return err
}

func monthStartUTC(t time.Time) time.Time {
	return time.Date(t.UTC().Year(), t.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
}

func addUsageCollectRun(ctx context.Context, tx pgx.Tx, uid uuid.UUID, costUSD float64) error {
	now := time.Now().UTC()
	day := now.Format(dateOnly)
	month := monthStartUTC(now).Format(dateOnly)
	if _, err := tx.Exec(ctx, `INSERT INTO comm_usage (user_id, month, runs, cost_usd) VALUES ($1,$2,1,$3)
		ON CONFLICT (user_id, month) DO UPDATE SET runs=comm_usage.runs+1, cost_usd=comm_usage.cost_usd+EXCLUDED.cost_usd`,
		uid, month, costUSD); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO comm_usage_days (user_id, day, runs, cost_collect) VALUES ($1,$2,1,$3)
		ON CONFLICT (user_id, day) DO UPDATE SET runs=comm_usage_days.runs+1, cost_collect=comm_usage_days.cost_collect+EXCLUDED.cost_collect`,
		uid, day, costUSD)
	return err
}

func addUsageCompact(ctx context.Context, tx pgx.Tx, uid uuid.UUID, costUSD float64, charsIn, charsOut int, ok, failed bool) error {
	now := time.Now().UTC()
	day := now.Format(dateOnly)
	month := monthStartUTC(now).Format(dateOnly)
	okInt, failInt := 0, 0
	if ok {
		okInt = 1
	}
	if failed {
		failInt = 1
	}
	if _, err := tx.Exec(ctx, `INSERT INTO comm_usage (user_id, month, cost_usd, compact_cost_usd) VALUES ($1,$2,$3,$3)
		ON CONFLICT (user_id, month) DO UPDATE SET cost_usd=comm_usage.cost_usd+EXCLUDED.cost_usd,
			compact_cost_usd=comm_usage.compact_cost_usd+EXCLUDED.compact_cost_usd`, uid, month, costUSD); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO comm_usage_days (user_id, day, cost_compact, chars_in, chars_out, compact_ok, compact_failed)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (user_id, day) DO UPDATE SET cost_compact=comm_usage_days.cost_compact+EXCLUDED.cost_compact,
			chars_in=comm_usage_days.chars_in+EXCLUDED.chars_in, chars_out=comm_usage_days.chars_out+EXCLUDED.chars_out,
			compact_ok=comm_usage_days.compact_ok+EXCLUDED.compact_ok, compact_failed=comm_usage_days.compact_failed+EXCLUDED.compact_failed`,
		uid, day, costUSD, charsIn, charsOut, okInt, failInt)
	return err
}

func addUsageSourceMessages(ctx context.Context, tx pgx.Tx, uid, item uuid.UUID, source string, messages int) error {
	if messages <= 0 {
		return nil
	}
	day := time.Now().UTC().Format(dateOnly)
	_, err := tx.Exec(ctx, `INSERT INTO comm_usage_source_days (user_id, day, item_id, source, messages) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (user_id, day, item_id, source) DO UPDATE SET messages=comm_usage_source_days.messages+EXCLUDED.messages`,
		uid, day, item, source, messages)
	return err
}

func addUsageCreatedNotes(ctx context.Context, tx pgx.Tx, uid uuid.UUID, created int) error {
	if created <= 0 {
		return nil
	}
	day := time.Now().UTC().Format(dateOnly)
	_, err := tx.Exec(ctx, `INSERT INTO comm_usage_days (user_id, day, created) VALUES ($1,$2,$3)
		ON CONFLICT (user_id, day) DO UPDATE SET created=comm_usage_days.created+EXCLUDED.created`, uid, day, created)
	return err
}
