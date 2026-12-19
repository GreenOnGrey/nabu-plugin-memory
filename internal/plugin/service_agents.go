package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// serviceAgentRun is one run shown in the run log of the memory-collector
// service agent of the core administration (FTR.NAB.MEM-0004 R4). The field
// names match the run contract of the core.
type serviceAgentRun struct {
	ID             uuid.UUID  `json:"id"`
	Agent          string     `json:"agent"`
	ClientName     string     `json:"clientName"`
	InitiatorEmail *string    `json:"initiator,omitempty"`
	Status         string     `json:"status"`
	Summary        *string    `json:"summary,omitempty"`
	ErrorClass     *string    `json:"errorClass,omitempty"`
	ErrorText      *string    `json:"errorText,omitempty"`
	StartedAt      time.Time  `json:"startedAt"`
	FinishedAt     *time.Time `json:"finishedAt,omitempty"`
	UserID         uuid.UUID  `json:"-"`
}

// ServiceAgentRunsHTTP serves GET /internal/v1/service-agent-runs/{name}:
// the most recent runs of the collector task across users.
func (s *Server) ServiceAgentRunsHTTP(w http.ResponseWriter, r *http.Request) error {
	name := chi.URLParam(r, "name")
	if name != "memory-collector" {
		return badCode(http.StatusNotFound, "not_found", "unknown service agent")
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return badCode(http.StatusBadRequest, "invalid_limit", "limit must be a positive integer")
		}
		if n > 100 {
			n = 100
		}
		limit = n
	}
	rows := []serviceAgentRun{}
	err := pgxBegin(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		cur, err := tx.Query(r.Context(), `SELECT r.id, r.user_id, r.status, r.summary, r.error_class, r.error_text, r.started_at, r.finished_at
			FROM memory_task_runs r
			JOIN memory_tasks t ON t.user_id = r.user_id AND t.kind = 'collect'
			WHERE r.started_at IS NOT NULL
			ORDER BY r.started_at DESC, r.id DESC
			LIMIT $1`, limit)
		if err != nil {
			return err
		}
		defer cur.Close()
		for cur.Next() {
			var run serviceAgentRun
			var uid uuid.UUID
			var started *time.Time
			run.Agent = name
			if err := cur.Scan(&run.ID, &uid, &run.Status, &run.Summary, &run.ErrorClass, &run.ErrorText, &started, &run.FinishedAt); err != nil {
				return err
			}
			if started != nil {
				run.StartedAt = *started
			}
			run.UserID = uid
			rows = append(rows, run)
		}
		return cur.Err()
	})
	if err != nil {
		return err
	}
	// Resolve user emails in one call to the core; a lookup failure leaves the
	// rows without an initiator instead of hiding the history.
	ids := map[uuid.UUID]bool{}
	for _, run := range rows {
		ids[run.UserID] = true
	}
	if len(ids) > 0 && s.cfg.CoreURL != "" && s.cfg.Secret != "" {
		if emails, err := s.coreUserEmails(r.Context(), ids); err == nil {
			for i := range rows {
				if email := emails[rows[i].UserID.String()]; email != "" {
					e := email
					rows[i].InitiatorEmail = &e
				}
			}
		}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, run := range rows {
		out = append(out, map[string]any{
			"id": run.ID, "agent": run.Agent, "clientId": uuid.Nil, "clientName": run.ClientName,
			"initiator": run.InitiatorEmail, "status": run.Status, "summary": run.Summary,
			"errorClass": run.ErrorClass, "errorText": run.ErrorText,
			"startedAt": run.StartedAt, "finishedAt": run.FinishedAt, "proxies": []string{},
		})
	}
	if len(rows) == 0 {
		out = []map[string]any{}
	}
	writeJSON(w, map[string]any{"items": out, "nextCursor": nil})
	return nil
}

// ServiceAgentStatsHTTP serves GET /internal/v1/service-agent-stats/{name}:
// the weekly run counters of the collector task.
func (s *Server) ServiceAgentStatsHTTP(w http.ResponseWriter, r *http.Request) error {
	name := chi.URLParam(r, "name")
	if name != "memory-collector" {
		return badCode(http.StatusNotFound, "not_found", "unknown service agent")
	}
	var runs, failed int
	err := pgxBegin(r.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		return tx.QueryRow(r.Context(), `SELECT count(*) FILTER (WHERE r.started_at > now() - interval '7 days'),
			count(*) FILTER (WHERE r.started_at > now() - interval '7 days' AND r.status = 'failed')
			FROM memory_task_runs r
			JOIN memory_tasks t ON t.user_id = r.user_id AND t.kind = 'collect'`).Scan(&runs, &failed)
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"runsWeek": runs, "failedWeek": failed})
	return nil
}

func (s *Server) coreUserEmails(ctx context.Context, ids map[uuid.UUID]bool) (map[string]string, error) {
	list := make([]uuid.UUID, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	body, _ := json.Marshal(map[string]any{"userIds": list})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(s.cfg.CoreURL, "/")+"/internal/v1/plugins/memory/users/emails", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.Secret)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("core users/emails returned HTTP %d", resp.StatusCode)
	}
	var out struct {
		Emails map[string]string `json:"emails"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Emails, nil
}

// syncCollectorModel mirrors the collection model into the visible
// memory-collector service agent of the core (FTR.NAB.MEM-0004 R4).
func (s *MemoryStore) syncCollectorModel(ctx context.Context, choice *CommChoice) {
	if s.CoreURL == "" || s.Secret == "" {
		return
	}
	body := map[string]any{}
	if choice != nil {
		body["connectionId"] = choice.ConnectionID
		body["model"] = choice.Model
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut,
		strings.TrimRight(s.CoreURL, "/")+"/internal/v1/plugins/memory/service-agents/memory-collector/model", bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.Secret)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}
