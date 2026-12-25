package plugin

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
)

const systemJobsKey = "memory_system_jobs"

type systemJobSpec struct {
	Kind     string
	Schedule string
	Payload  map[string]any
}

// systemJobs are the instance-level jobs of the plugin: night compaction,
// vector recomputation, retention cleanup and hourly usage-level snapshots
// (FTR.NAB.MEM-0004 R4, R6).
var systemJobs = []systemJobSpec{
	{Kind: "memory.compact", Schedule: "*/10 * * * *", Payload: map[string]any{"limit": 50}},
	{Kind: "memory.embed", Schedule: "* * * * *", Payload: map[string]any{"limit": 250}},
	{Kind: "memory.cleanup", Schedule: "30 3 * * *", Payload: map[string]any{}},
	{Kind: "memory.levels", Schedule: "0 * * * *", Payload: map[string]any{}},
	{Kind: "memory.review", Schedule: "* * * * *", Payload: map[string]any{"limit": 20}},
}

// reconcileSystemJobs makes sure the recurring instance jobs exist in the core
// plugin scheduler. Their ids are kept in plugin_settings; a job removed in the
// core is created again on the next tick.
func (s *Server) reconcileSystemJobs(ctx context.Context) {
	if s.cfg.CoreURL == "" || s.cfg.Secret == "" {
		return
	}
	ids := map[string]string{}
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT value FROM plugin_settings WHERE key=$1`, systemJobsKey).Scan(&raw); err == nil {
		_ = json.Unmarshal(raw, &ids)
	}
	changed := false
	for _, spec := range systemJobs {
		if id := ids[spec.Kind]; id != "" {
			status, _, err := s.comm.coreJobCall(ctx, http.MethodGet, "/jobs/"+id, nil)
			if err == nil && status == http.StatusOK {
				continue
			}
			if err != nil || status != http.StatusNotFound {
				slog.WarnContext(ctx, "memory system job check", "kind", spec.Kind, "job", id, "status", status, "err", err)
				continue
			}
		}
		status, body, err := s.comm.coreJobCall(ctx, http.MethodPost, "/jobs", map[string]any{
			"kind": spec.Kind, "schedule": spec.Schedule, "payload": spec.Payload,
		})
		if err != nil || status >= 400 {
			slog.WarnContext(ctx, "memory system job create", "kind", spec.Kind, "status", status, "err", err)
			continue
		}
		var out struct {
			ID uuid.UUID `json:"id"`
		}
		if json.Unmarshal(body, &out) != nil || out.ID == uuid.Nil {
			slog.WarnContext(ctx, "memory system job answer", "kind", spec.Kind, "body", string(body))
			continue
		}
		ids[spec.Kind] = out.ID.String()
		changed = true
	}
	if !changed {
		return
	}
	value, _ := json.Marshal(ids)
	if _, err := s.pool.Exec(ctx, `INSERT INTO plugin_settings (key, value) VALUES ($1, $2::jsonb)
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, systemJobsKey, string(value)); err != nil {
		slog.WarnContext(ctx, "memory system jobs store", "err", err)
	}
}
