package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type memoryTaskRun struct {
	RunID     uuid.UUID
	TaskID    uuid.UUID
	UserID    uuid.UUID
	Kind      string
	StartedAt time.Time
}

type taskLastRun struct {
	At      time.Time `json:"at"`
	Status  string    `json:"status"`
	Summary *string   `json:"summary"`
	Error   *string   `json:"error,omitempty"`
}

func stringPtr(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// startMemoryTaskRun records a run of a memory task when the core starts the
// plugin job that belongs to it. Jobs without a memory_tasks row (compact,
// embed and direct calls) are not shown in the user's tasks list.
func (s *Server) startMemoryTaskRun(ctx context.Context, uid uuid.UUID, in jobRequest) *memoryTaskRun {
	if in.JobID == uuid.Nil {
		return nil
	}
	runID := in.RunID
	if runID == uuid.Nil {
		runID = uuid.New()
	}
	started := time.Now().UTC()
	var out *memoryTaskRun
	err := pgxBegin(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		var taskID *uuid.UUID
		var kind string
		err := tx.QueryRow(ctx, `SELECT task_id, kind FROM memory_tasks WHERE user_id=$1 AND job_id=$2`, uid, in.JobID).Scan(&taskID, &kind)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		tid := in.JobID
		if taskID != nil {
			tid = *taskID
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memory_task_runs (id, task_id, user_id, status, started_at)
			VALUES ($1,$2,$3,'running',$4)
			ON CONFLICT (id) DO UPDATE SET status='running', started_at=EXCLUDED.started_at,
				finished_at=NULL, summary=NULL, error_class=NULL, error_text=NULL`,
			runID, tid, uid, started); err != nil {
			return err
		}
		lr, _ := json.Marshal(taskLastRun{At: started, Status: "running"})
		if _, err := tx.Exec(ctx, `UPDATE memory_tasks SET last_run=$3::jsonb WHERE user_id=$1 AND kind=$2`,
			uid, kind, string(lr)); err != nil {
			return err
		}
		out = &memoryTaskRun{RunID: runID, TaskID: tid, UserID: uid, Kind: kind, StartedAt: started}
		return nil
	})
	if err != nil {
		slog.WarnContext(ctx, "memory task run start", "job", in.JobID, "err", err)
		return nil
	}
	return out
}

func (s *Server) finishMemoryTaskRun(ctx context.Context, run memoryTaskRun, ok bool, summary, errText string) {
	status := "succeeded"
	var class *string
	if !ok {
		status = "failed"
		c := "error"
		class = &c
	}
	if !ok {
		summary = ""
	}
	summary = clipRunes(strings.TrimSpace(summary), 300)
	errText = clipRunes(strings.TrimSpace(errText), 500)
	lr, _ := json.Marshal(taskLastRun{
		At:      run.StartedAt,
		Status:  status,
		Summary: stringPtr(summary),
		Error:   stringPtr(errText),
	})
	err := pgxBegin(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE memory_task_runs SET status=$2, summary=NULLIF($3,''), error_class=$4,
			error_text=NULLIF($5,''), finished_at=now() WHERE id=$1`,
			run.RunID, status, summary, class, errText); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE memory_tasks SET last_run=$3::jsonb WHERE user_id=$1 AND kind=$2`,
			run.UserID, run.Kind, string(lr))
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "memory task run finish", "run", run.RunID, "err", err)
	}
}

func jobRunSummary(kind string, raw []byte) string {
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return ""
	}
	num := func(key string) int {
		if v, ok := out[key].(float64); ok {
			return int(v)
		}
		return 0
	}
	switch kind {
	case "memory.collect":
		notes, messages, batches := num("notes"), num("messages"), num("batches")
		if notes == 0 && messages == 0 && batches == 0 {
			return "new:0"
		}
		return fmt.Sprintf("messages:%d notes:%d", messages, notes)
	case "memory.digest":
		items := num("items")
		if items == 0 {
			return "nothing_to_remind"
		}
		return fmt.Sprintf("items:%d", items)
	}
	return ""
}
