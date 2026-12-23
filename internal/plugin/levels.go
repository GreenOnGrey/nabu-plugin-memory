package plugin

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// SnapshotLevels writes the number of records of every user by level and the
// numbers of commitments for the current UTC day into comm_level_days
// (FTR.NAB.MEM-0001 R25, R26, FTR.NAB.MEM-0004). A later snapshot of the same
// day replaces the earlier one. It runs as maintenance so it sees every user.
func (s *CommStore) SnapshotLevels(ctx context.Context) error {
	return pgxBegin(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('nabu:comm:levels'))`); err != nil {
			return err
		}
		now := time.Now().UTC()
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		if _, err := tx.Exec(ctx, `DELETE FROM comm_level_days WHERE day = $1`, day); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO comm_level_days (user_id, day, level, records)
			SELECT user_id, $1, level, count(*) FROM comm_notes GROUP BY user_id, level`, day); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO comm_level_days (user_id, day, level, records)
			SELECT user_id, $1, k, n FROM (
				SELECT user_id, 'commitments_open' AS k, count(*) FILTER (WHERE state = 'open') AS n FROM commitments GROUP BY user_id
				UNION ALL SELECT user_id, 'commitments_overdue', count(*) FILTER (WHERE state = 'open' AND due < $1) FROM commitments GROUP BY user_id
				UNION ALL SELECT user_id, 'commitments_closed', count(*) FILTER (WHERE state <> 'open' AND (closed_at AT TIME ZONE 'UTC')::date = $1) FROM commitments GROUP BY user_id
			) x WHERE n > 0`, day)
		return err
	})
}
