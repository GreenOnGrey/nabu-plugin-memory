package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	eventArchived = "user.archived"
	eventRestored = "user.restored"
	eventPurged   = "user.purged"
)

type lifecycleEvent struct {
	EventID string     `json:"eventId"`
	Type    string     `json:"type"`
	UserID  uuid.UUID  `json:"userId"`
	At      time.Time  `json:"at"`
	PurgeAt *time.Time `json:"purgeAfter,omitempty"`
}

// EventsHTTP receives user lifecycle events from nabu-core (FTR.NAB.MEM-0004 R6).
// Archive and restore keep every row; only user.purged removes data.
func (s *Server) EventsHTTP(w http.ResponseWriter, r *http.Request) error {
	var in lifecycleEvent
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	if in.UserID == uuid.Nil {
		return bad(http.StatusUnprocessableEntity, "userId is required")
	}
	switch in.Type {
	case eventArchived:
		err := pgxBegin(r.Context(), s.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
				return err
			}
			_, err := tx.Exec(r.Context(), `INSERT INTO plugin_user_state (user_id, archived_at) VALUES ($1, now())
				ON CONFLICT (user_id) DO UPDATE SET archived_at=now(), updated_at=now()`, in.UserID)
			return err
		})
		if err != nil {
			return err
		}
	case eventRestored:
		err := pgxBegin(r.Context(), s.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
				return err
			}
			_, err := tx.Exec(r.Context(), `UPDATE plugin_user_state SET archived_at=NULL, updated_at=now() WHERE user_id=$1`, in.UserID)
			return err
		})
		if err != nil {
			return err
		}
	case eventPurged:
		if err := s.purgeUser(r.Context(), in.UserID); err != nil {
			return err
		}
	default:
		return bad(http.StatusUnprocessableEntity, "unknown lifecycle event")
	}
	writeJSON(w, map[string]any{"ok": true})
	return nil
}

func pgxBegin(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
