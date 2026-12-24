package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// taskCron derives the core plugin-job cron expression from the task settings.
func taskCron(kind string, settings map[string]any) string {
	timePart := func() (int, int) {
		v, _ := settings["time"].(string)
		if v == "" {
			v = "09:00"
		}
		parts := strings.Split(v, ":")
		h, m := 9, 0
		if len(parts) == 2 {
			if n, err := strconv.Atoi(parts[0]); err == nil {
				h = n
			}
			if n, err := strconv.Atoi(parts[1]); err == nil {
				m = n
			}
		}
		return h, m
	}
	intSetting := func(key string, def int) int {
		switch v := settings[key].(type) {
		case float64:
			return int(v)
		case int:
			return v
		case json.Number:
			if n, err := v.Int64(); err == nil {
				return int(n)
			}
		}
		return def
	}
	intList := func(key string, def []int) []string {
		var out []string
		switch v := settings[key].(type) {
		case []any:
			for _, x := range v {
				switch n := x.(type) {
				case float64:
					out = append(out, strconv.Itoa(int(n)))
				case int:
					out = append(out, strconv.Itoa(n))
				}
			}
		case []int:
			for _, n := range v {
				out = append(out, strconv.Itoa(n))
			}
		}
		if len(out) == 0 {
			for _, n := range def {
				out = append(out, strconv.Itoa(n))
			}
		}
		return out
	}
	switch kind {
	case "digest_day":
		h, m := timePart()
		return fmt.Sprintf("%d %d * * %s", m, h, strings.Join(intList("days", []int{1, 2, 3, 4, 5}), ","))
	case "digest_week":
		h, m := timePart()
		return fmt.Sprintf("%d %d * * %d", m, h, intSetting("weekday", 1))
	default:
		switch v, _ := settings["interval"].(string); v {
		case "15m":
			return "*/15 * * * *"
		case "4h":
			return "0 */4 * * *"
		case "1d":
			return "0 0 * * *"
		default:
			return "0 * * * *"
		}
	}
}

func coreJobKind(kind string) string {
	if kind == "collect" {
		return "memory.collect"
	}
	return "memory.digest"
}

func (c *CommStore) coreJobCall(ctx context.Context, method, path string, body any) (int, []byte, error) {
	if c.CoreURL == "" || c.Secret == "" {
		return 0, nil, fmt.Errorf("core plugin API is not configured")
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.CoreURL, "/")+"/internal/v1/plugins/memory"+path, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, data, nil
}

// updateTaskJobSchedule updates the cron and payload of an existing core job
// without changing its state.
func (c *CommStore) updateTaskJobSchedule(ctx context.Context, task *memoryTask) error {
	if c.CoreURL == "" || c.Secret == "" || task.JobID == nil {
		return nil
	}
	status, raw, err := c.coreJobCall(ctx, http.MethodPatch, "/jobs/"+task.JobID.String(), map[string]any{
		"schedule": taskCron(task.Kind, task.Settings),
		"payload":  map[string]any{"kind": task.Kind, "settings": task.Settings},
	})
	if err != nil {
		return err
	}
	if status >= 400 {
		return fmt.Errorf("memory task job update: status %d: %s", status, strings.TrimSpace(string(raw)))
	}
	return nil
}

// syncTaskJob keeps the core plugin_jobs entry in step with a memory task
// (FTR.NAB.PLG-0001 R6, FTR.NAB.MEM-0004 R6). It is best-effort: the task
// settings are stored locally even if the core API is temporarily unavailable;
// the next patch synchronises the job again.
func (s *CommStore) syncTaskJob(ctx context.Context, uid uuid.UUID, task *memoryTask, jobID *uuid.UUID) *uuid.UUID {
	if s.CoreURL == "" || s.Secret == "" {
		return jobID
	}
	payload := map[string]any{"kind": task.Kind, "settings": task.Settings}
	if !task.Enabled {
		if jobID != nil {
			status, _, err := s.coreJobCall(ctx, http.MethodPatch, "/jobs/"+jobID.String(), map[string]any{"state": "paused"})
			if err != nil || status >= 400 {
				slog.WarnContext(ctx, "memory task job pause", "task", task.Kind, "job", jobID, "status", status, "err", err)
			}
		}
		return jobID
	}
	schedule := taskCron(task.Kind, task.Settings)
	if jobID != nil {
		status, _, err := s.coreJobCall(ctx, http.MethodPatch, "/jobs/"+jobID.String(), map[string]any{
			"schedule": schedule, "state": "active", "payload": payload,
		})
		if err == nil && status < 400 {
			s.storeTaskJob(ctx, uid, task.Kind, *jobID)
			return jobID
		}
		if err == nil && status != http.StatusNotFound {
			slog.WarnContext(ctx, "memory task job update", "task", task.Kind, "job", jobID, "status", status)
			return jobID
		}
	}
	status, raw, err := s.coreJobCall(ctx, http.MethodPost, "/jobs", map[string]any{
		"kind": coreJobKind(task.Kind), "schedule": schedule, "payload": payload, "userId": uid,
	})
	if err != nil || status >= 400 {
		slog.WarnContext(ctx, "memory task job create", "task", task.Kind, "status", status, "err", err)
		return jobID
	}
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	if json.Unmarshal(raw, &out) != nil || out.ID == uuid.Nil {
		slog.WarnContext(ctx, "memory task job create answer", "task", task.Kind, "body", string(raw))
		return jobID
	}
	s.storeTaskJob(ctx, uid, task.Kind, out.ID)
	return &out.ID
}

func (s *CommStore) storeTaskJob(ctx context.Context, uid uuid.UUID, kind string, jobID uuid.UUID) {
	if err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE memory_tasks SET job_id=$3, task_id=COALESCE(task_id,$3) WHERE user_id=$1 AND kind=$2`, uid, kind, jobID)
		return err
	}); err != nil {
		slog.WarnContext(ctx, "memory task job id store", "task", kind, "err", err)
	}
}

// jobInError asks the core whether the plugin job is stopped in the error
// state after exhausted attempts. A missing job is recreated; an unavailable
// core answers false so the next minute retries without touching the job.
func (s *CommStore) jobInError(ctx context.Context, jobID uuid.UUID) bool {
	status, raw, err := s.coreJobCall(ctx, http.MethodGet, "/jobs/"+jobID.String(), nil)
	if err != nil {
		return false
	}
	if status == http.StatusNotFound {
		return true
	}
	if status >= 400 {
		return false
	}
	var job struct {
		State string `json:"state"`
	}
	if json.Unmarshal(raw, &job) != nil {
		return false
	}
	return job.State == "error"
}

// reconcileCollectIntervals moves collect tasks left on an interval that the
// installation no longer offers to the nearest available one. It runs at startup
// and periodically, so a settings change made before this version or a task
// imported later converges without another admin save.
func (s *Server) reconcileCollectIntervals(ctx context.Context) {
	iv, err := (&MemoryStore{Pool: s.pool}).intervals(ctx)
	if err != nil {
		slog.WarnContext(ctx, "memory collect intervals query", "err", err)
		return
	}
	changed, err := (&MemoryStore{Pool: s.pool, CoreURL: s.cfg.CoreURL, Secret: s.cfg.Secret}).migrateCollectTasks(ctx, iv, nil)
	if err != nil {
		slog.WarnContext(ctx, "memory collect intervals reconcile", "err", err)
		return
	}
	syncChangedTasks(ctx, s.comm, changed)
}

// reconcileTaskJobs creates the core plugin_jobs entries for active memory
// tasks that have no job yet, e.g. tasks imported by the data migration
// (FTR.NAB.MEM-0004 R3, R6), and reactivates an active task's job stopped in
// the error state. It runs at startup and periodically; while the core API is
// down (when the plugin starts before the core) the
// next tick retries.
func (s *Server) reconcileTaskJobs(ctx context.Context) {
	if s.cfg.CoreURL == "" || s.cfg.Secret == "" {
		return
	}
	type activeTask struct {
		uid  uuid.UUID
		task memoryTask
	}
	var active []activeTask
	err := pgxBegin(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT user_id, `+memoryTaskCols+` FROM memory_tasks
			WHERE enabled AND status='active'`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			task, uid, err := scanMemoryTaskRow(rows, true)
			if err != nil {
				return err
			}
			active = append(active, activeTask{uid: uid, task: task})
		}
		return rows.Err()
	})
	if err != nil {
		slog.WarnContext(ctx, "memory task job reconcile query", "err", err)
		return
	}
	for i := range active {
		task := &active[i].task
		if task.JobID != nil && !s.comm.jobInError(ctx, *task.JobID) {
			continue
		}
		s.comm.syncTaskJob(ctx, active[i].uid, task, task.JobID)
	}
}
