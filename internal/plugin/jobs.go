package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type jobRequest struct {
	JobID      uuid.UUID       `json:"jobId"`
	RunID      uuid.UUID       `json:"runId"`
	Kind       string          `json:"kind"`
	Payload    json.RawMessage `json:"payload"`
	UserID     *uuid.UUID      `json:"userId"`
	LeaseUntil *time.Time      `json:"leaseUntil"`
}

// JobHTTP runs one scheduled plugin job (FTR.NAB.PLG-0001 R6, FTR.NAB.MEM-0004 R4).
func (s *Server) JobHTTP(w http.ResponseWriter, r *http.Request) error {
	var in jobRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	kind := chi.URLParam(r, "kind")
	switch kind {
	case "memory.collect":
		if in.UserID == nil || *in.UserID == uuid.Nil {
			return bad(http.StatusUnprocessableEntity, "userId is required for memory.collect")
		}
		return s.runCollectJob(w, r, in)
	case "memory.digest", "memory.compact", "memory.embed":
		return bad(http.StatusNotImplemented, "job kind "+kind+" is not moved yet")
	default:
		return bad(http.StatusNotFound, "unknown job kind")
	}
}

func (s *Server) runCollectJob(w http.ResponseWriter, r *http.Request, in jobRequest) error {
	if s.cfg.CoreURL == "" {
		return bad(http.StatusServiceUnavailable, "NABU_CORE_URL is not configured")
	}
	if s.cfg.Secret == "" {
		return bad(http.StatusServiceUnavailable, "PLUGIN_SECRET is not configured")
	}
	payload := in.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	var input any
	if err := json.Unmarshal(payload, &input); err != nil {
		return bad(http.StatusBadRequest, "payload is invalid JSON")
	}
	key := in.JobID.String() + ":" + in.RunID.String()
	body, _ := json.Marshal(map[string]any{
		"agent":          "memory-collector",
		"userId":         *in.UserID,
		"input":          input,
		"idempotencyKey": key,
	})
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(s.cfg.CoreURL, "/")+"/internal/v1/plugins/memory/agent-runs", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.Secret)
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return bad(http.StatusBadGateway, "core agent-runs: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return bad(http.StatusBadGateway, fmt.Sprintf("core agent-runs returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
	}
	var out struct {
		RunID  string `json:"runId"`
		Status string `json:"status"`
	}
	_ = json.Unmarshal(raw, &out)
	writeJSON(w, map[string]any{"runId": out.RunID, "status": out.Status, "result": "ok"})
	return nil
}

// purgeUser removes every row of a user from the plugin database (user.purged only).
func (s *Server) purgeUser(ctx context.Context, uid uuid.UUID) error {
	return pgxBegin(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('nabu.maintenance', 'on', true)`); err != nil {
			return err
		}
		tables := []string{
			"comm_batch_reads", "comm_batches", "comm_cursors", "comm_skipped",
			"comm_note_vectors", "comm_tag_removals", "comm_pair_days", "comm_tag_days",
			"comm_note_days", "comm_level_days", "comm_usage_source_days", "comm_usage_days",
			"comm_usage", "comm_compact_state", "comm_meetings",
			"commitments", "comm_note_tags", "comm_note_messages", "comm_notes",
			"comm_people", "comm_topics", "comm_tombstones", "comm_settings",
			"memory_tasks", "memories", "plugin_user_state",
		}
		for _, table := range tables {
			if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE user_id=$1`, uid); err != nil {
				return err
			}
		}
		return nil
	})
}
