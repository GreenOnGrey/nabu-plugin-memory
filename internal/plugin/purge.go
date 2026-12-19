package plugin

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Purged is what a run of the retention removed (FTR.NAB.MEM-0004 R6,
// FTR.NAB.CMN-0003 R23, FTR.NAB.MEM-0001 R16).
type Purged struct {
	Notes, People, Topics, Tombstones, Batches int64
	ChatCommitments                            int64
}

// Purge applies the retention of notes to active users only: archived users
// keep their rows until the core purges the account after purge_after.
func (s *CommStore) Purge(ctx context.Context) (Purged, error) {
	var out Purged
	st, err := (&MemoryStore{Pool: s.Pool}).commSettings(ctx)
	if err != nil {
		return out, err
	}
	err = pgxBegin(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		const doomed = `n.last_at < now() - make_interval(months => $1)
			AND NOT EXISTS (SELECT 1 FROM commitments c WHERE c.user_id=n.user_id AND c.note_id=n.id AND c.state='open')
			AND NOT EXISTS (SELECT 1 FROM plugin_user_state s WHERE s.user_id=n.user_id AND s.archived_at IS NOT NULL)`
		rows, err := tx.Query(ctx, `SELECT d.user_id, array_agg(DISTINCT d.day) FROM comm_note_days d
			JOIN comm_notes n ON n.user_id=d.user_id AND n.id=d.note_id WHERE `+doomed+` GROUP BY 1`, st.RetentionMonths)
		if err != nil {
			return err
		}
		days := map[uuid.UUID][]time.Time{}
		for rows.Next() {
			var uid uuid.UUID
			var ds []time.Time
			if err := rows.Scan(&uid, &ds); err != nil {
				rows.Close()
				return err
			}
			days[uid] = ds
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM comm_meeting_audio a USING comm_meetings m
			JOIN comm_notes n ON n.user_id=m.user_id AND n.id=m.note_id
			WHERE a.user_id=m.user_id AND a.meeting_id=m.id AND `+doomed, st.RetentionMonths); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `WITH gone AS (
				DELETE FROM comm_notes n WHERE `+doomed+`
				RETURNING n.user_id),
			per AS (SELECT user_id, count(*) AS n FROM gone GROUP BY user_id),
			upd AS (UPDATE comm_settings cs SET notes_count = GREATEST(cs.notes_count - per.n, 0) FROM per WHERE cs.user_id = per.user_id)
			SELECT COALESCE(sum(n), 0) FROM per`, st.RetentionMonths).Scan(&out.Notes); err != nil {
			return err
		}
		for uid, ds := range days {
			if err := refreshDays(ctx, tx, uid, ds); err != nil {
				return err
			}
		}
		for _, q := range []struct {
			dst *int64
			sql string
			arg bool
		}{
			{&out.ChatCommitments, `DELETE FROM commitments WHERE note_id IS NULL AND state <> 'open'
				AND closed_at < now() - make_interval(months => $1)`, true},
			{&out.People, `DELETE FROM comm_people p WHERE NOT EXISTS (
				SELECT 1 FROM comm_note_tags t WHERE t.user_id=p.user_id AND t.kind='person' AND t.tag_id=p.id)
				AND NOT EXISTS (SELECT 1 FROM commitments c WHERE c.person_id=p.id)
				AND NOT EXISTS (SELECT 1 FROM plugin_user_state s WHERE s.user_id=p.user_id AND s.archived_at IS NOT NULL)`, false},
			{&out.Topics, `DELETE FROM comm_topics p WHERE NOT EXISTS (
				SELECT 1 FROM comm_note_tags t WHERE t.user_id=p.user_id AND t.kind='topic' AND t.tag_id=p.id)
				AND NOT EXISTS (SELECT 1 FROM plugin_user_state s WHERE s.user_id=p.user_id AND s.archived_at IS NOT NULL)`, false},
			{&out.Tombstones, `DELETE FROM comm_tombstones WHERE deleted_at < now() - make_interval(months => $1)`, true},
			{&out.Batches, `DELETE FROM comm_batches WHERE created_at < now() - interval '7 days'`, false},
			{new(int64), `DELETE FROM comm_skipped WHERE seen_at < now() - interval '90 days'`, false},
		} {
			var tag interface{ RowsAffected() int64 }
			var err error
			if q.arg {
				tag, err = tx.Exec(ctx, q.sql, st.RetentionMonths)
			} else {
				tag, err = tx.Exec(ctx, q.sql)
			}
			if err != nil {
				return err
			}
			*q.dst = tag.RowsAffected()
		}
		return nil
	})
	return out, err
}
