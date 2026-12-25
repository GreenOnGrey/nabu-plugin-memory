package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/GreenOnGrey/nabu-plugin-memory/internal/collect"
)

type collectSourceRef struct {
	ItemID uuid.UUID `json:"itemId"`
	Source string    `json:"source"`
}

// adapterForSource finds the moved adapter that gives the source key.
func adapterForSource(source string) (collect.Adapter, bool) {
	for _, kind := range collect.Kinds() {
		ad, ok := collect.Get(kind)
		if !ok {
			continue
		}
		for _, src := range ad.Sources() {
			if src.Key == source {
				return ad, true
			}
		}
	}
	return nil, false
}

// CollectCommitmentsEnabled reports the user's explicit switch for collecting
// commitments (FTR.NAB.MEM-0005 R7, R8). Missing setting means off.
func (s *CommStore) CollectCommitmentsEnabled(ctx context.Context, uid uuid.UUID) bool {
	sources, enabled, err := s.collectSources(ctx, uid)
	_ = sources
	return err == nil && enabled
}

func (s *CommStore) collectSources(ctx context.Context, uid uuid.UUID) ([]collectSourceRef, bool, error) {
	var raw []byte
	err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT settings FROM memory_tasks WHERE user_id=$1 AND kind='collect'`, uid).Scan(&raw)
	})
	if err == pgx.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var settings struct {
		Sources            []collectSourceRef `json:"sources"`
		CollectCommitments bool               `json:"collectCommitments"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, false, err
	}
	return settings.Sources, settings.CollectCommitments, nil
}

// tickCollection creates batches from the changed threads of the user's
// configured sources using the plugin-owned adapters and the core source tool
// proxy (FTR.NAB.MEM-0004 R4).
func (s *CommStore) tickCollection(ctx context.Context, uid uuid.UUID) (batches, threads int, err error) {
	sources, collectCommitments, err := s.collectSources(ctx, uid)
	if err != nil {
		return 0, 0, err
	}
	connected := map[uuid.UUID]bool{}
	if items, err := s.coreSourcesFor(ctx, uid); err == nil {
		for _, item := range items {
			connected[item.ID] = item.Connected
		}
	}
	now := time.Now().UTC()
	for _, ref := range sources {
		ad, ok := adapterForSource(ref.Source)
		if !ok {
			continue
		}
		// A source selected earlier but not connected (or disconnected since) is
		// skipped: the other sources of the task keep collecting (R17).
		if isConnected, exists := connected[ref.ItemID]; exists && !isConnected {
			continue
		}
		var cursor string
		_ = s.asUser(ctx, uid, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT COALESCE(cursor,'') FROM comm_cursors WHERE user_id=$1 AND item_id=$2 AND source=$3`,
				uid, ref.ItemID, ref.Source).Scan(&cursor)
		})
		caller := func(cctx context.Context, tool string, args any) (json.RawMessage, error) {
			return s.callSourceTool(cctx, uid, ref.ItemID, tool, args)
		}
		since := now.AddDate(0, 0, -7)
		changes, err := ad.Changes(ctx, caller, ref.Source, cursor, since, now, collect.Exclusions{Location: time.UTC})
		if err != nil {
			return batches, threads, fmt.Errorf("source %s changes: %w", ref.Source, err)
		}
		if len(changes.Threads) == 0 {
			if changes.Cursor != "" {
				_ = s.asUser(ctx, uid, func(tx pgx.Tx) error {
					_, err := tx.Exec(ctx, `INSERT INTO comm_cursors (user_id,item_id,source,cursor) VALUES ($1,$2,$3,$4)
						ON CONFLICT (user_id,item_id,source) DO UPDATE SET cursor=EXCLUDED.cursor, last_success_at=now()`,
						uid, ref.ItemID, ref.Source, changes.Cursor)
					return err
				})
			}
			continue
		}
		rawThreads, _ := json.Marshal(changes.Threads)
		if err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO comm_batches (user_id, item_id, source, threads, status, kind, collect_commitments)
				VALUES ($1,$2,$3,$4,'queued','collect',$5)`, uid, ref.ItemID, ref.Source, rawThreads, collectCommitments); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO comm_cursors (user_id,item_id,source,cursor,pending_cursor) VALUES ($1,$2,$3,COALESCE(NULLIF($4,''),''),$5)
				ON CONFLICT (user_id,item_id,source) DO UPDATE SET pending_cursor=EXCLUDED.pending_cursor`, uid, ref.ItemID, ref.Source, cursor, changes.Cursor)
			return err
		}); err != nil {
			return batches, threads, err
		}
		batches++
		threads += len(changes.Threads)
	}
	return batches, threads, nil
}

var _ = strings.TrimSpace
