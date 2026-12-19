package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var taskKinds = []string{"collect", "digest_day", "digest_week"}

type memoryTask struct {
	Kind      string         `json:"kind"`
	Enabled   bool           `json:"enabled"`
	TaskID    *uuid.UUID     `json:"taskId"`
	Settings  map[string]any `json:"settings"`
	Status    string         `json:"status"`
	PauseKind *string        `json:"pauseKind"`
	NextRunAt *time.Time     `json:"nextRunAt"`
	LastRun   any            `json:"lastRun"`
	Schedule  any            `json:"schedule"`
	JobID     *uuid.UUID     `json:"-"`
}

type taskSchedule struct {
	Kind     string     `json:"kind"`
	At       *time.Time `json:"at,omitempty"`
	Cron     string     `json:"cron,omitempty"`
	Timezone string     `json:"timezone"`
	Human    string     `json:"human,omitempty"`
}

const memoryTaskCols = `kind, enabled, settings, task_id, schedule_kind, run_at, COALESCE(cron,''), timezone, channel,
	COALESCE(status,'off'), pause_kind, pause_reason, next_run_at, failures, last_run, created_at, COALESCE(title,''), COALESCE(instruction,''), job_id`

func scanMemoryTask(row pgx.Row) (memoryTask, error) {
	t, _, err := scanMemoryTaskRow(row, false)
	return t, err
}

func scanMemoryTaskRow(row pgx.Row, withUser bool) (memoryTask, uuid.UUID, error) {
	var (
		userID         uuid.UUID
		kind           string
		enabled        bool
		raw            []byte
		taskID         *uuid.UUID
		scheduleKind   *string
		runAt          *time.Time
		cron, timezone string
		channel        string
		status         string
		pauseKind      *string
		pauseReason    *string
		nextRunAt      *time.Time
		failures       int
		lastRunRaw     []byte
		createdAt      *time.Time
		title, instr   string
		jobID          *uuid.UUID
	)
	dest := []any{&kind, &enabled, &raw, &taskID, &scheduleKind, &runAt, &cron, &timezone, &channel,
		&status, &pauseKind, &pauseReason, &nextRunAt, &failures, &lastRunRaw, &createdAt, &title, &instr, &jobID}
	if withUser {
		dest = append([]any{&userID}, dest...)
	}
	if err := row.Scan(dest...); err != nil {
		return memoryTask{}, uuid.Nil, err
	}
	t := defaultTask(kind)
	t.Enabled = enabled
	t.TaskID = taskID
	t.JobID = jobID
	t.PauseKind = pauseKind
	t.NextRunAt = nextRunAt
	t.Status = status
	if status == "" {
		if enabled {
			t.Status = "active"
		} else {
			t.Status = "off"
		}
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &t.Settings)
	}
	if len(lastRunRaw) > 0 && string(lastRunRaw) != "null" {
		var lr any
		if json.Unmarshal(lastRunRaw, &lr) == nil {
			t.LastRun = lr
		}
	}
	if scheduleKind != nil && *scheduleKind != "" {
		human := *scheduleKind
		if cron != "" {
			human = cron
		} else if runAt != nil {
			human = runAt.Format(time.RFC3339)
		}
		t.Schedule = taskSchedule{Kind: *scheduleKind, At: runAt, Cron: cron, Timezone: timezone, Human: human}
	}
	_ = failures
	_ = pauseReason
	_ = channel
	_ = createdAt
	_ = title
	_ = instr
	return t, userID, nil
}

func defaultTask(kind string) memoryTask {
	settings := map[string]any{}
	switch kind {
	case "collect":
		settings = map[string]any{"sources": []any{}, "interval": "1h", "roundTheClock": false, "exclusions": map[string]any{"senders": []any{}, "folders": []any{}, "chats": []any{}}}
	case "digest_day":
		settings = map[string]any{"time": "09:00", "days": []int{1, 2, 3, 4, 5}, "channel": "web"}
	case "digest_week":
		settings = map[string]any{"weekday": 1, "time": "09:00", "channel": "web"}
	}
	return memoryTask{Kind: kind, Enabled: false, Settings: settings, Status: "off"}
}

func (s *CommStore) tasks(ctx context.Context, tx pgx.Tx, uid uuid.UUID) ([]memoryTask, error) {
	byKind := map[string]memoryTask{}
	rows, err := tx.Query(ctx, `SELECT `+memoryTaskCols+` FROM memory_tasks WHERE user_id=$1`, uid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		t, err := scanMemoryTask(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		byKind[t.Kind] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]memoryTask, 0, len(taskKinds))
	for _, kind := range taskKinds {
		if t, ok := byKind[kind]; ok {
			out = append(out, t)
		} else {
			out = append(out, defaultTask(kind))
		}
	}
	return out, nil
}

func (s *CommStore) TasksHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	var out []memoryTask
	err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var err error
		out, err = s.tasks(r.Context(), tx, uid)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"items": out})
	return nil
}

func (s *CommStore) PatchTaskHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	kind := chi.URLParam(r, "kind")
	valid := false
	for _, k := range taskKinds {
		valid = valid || k == kind
	}
	if !valid {
		return bad(http.StatusNotFound, "unknown memory task kind")
	}
	var in struct {
		Enabled  *bool          `json:"enabled"`
		Settings map[string]any `json:"settings"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	var out memoryTask
	err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		t, err := scanMemoryTask(tx.QueryRow(r.Context(), `SELECT `+memoryTaskCols+` FROM memory_tasks WHERE user_id=$1 AND kind=$2`, uid, kind))
		if err == pgx.ErrNoRows {
			out = defaultTask(kind)
		} else if err != nil {
			return err
		} else {
			out = t
		}
		if in.Enabled != nil {
			out.Enabled = *in.Enabled
		}
		if in.Settings != nil {
			for k, v := range in.Settings {
				out.Settings[k] = v
			}
		}
		if out.Enabled {
			out.Status = "active"
			if out.PauseKind != nil && *out.PauseKind == "archived" {
				out.PauseKind = nil
			}
		} else {
			out.Status = "off"
		}
		b, _ := json.Marshal(out.Settings)
		_, err = tx.Exec(r.Context(), `INSERT INTO memory_tasks (user_id, kind, enabled, settings, status) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (user_id, kind) DO UPDATE SET enabled=EXCLUDED.enabled, settings=EXCLUDED.settings, status=EXCLUDED.status, updated_at=now()`,
			uid, kind, out.Enabled, b, out.Status)
		return err
	})
	if err != nil {
		return err
	}
	out.JobID = s.syncTaskJob(r.Context(), uid, &out, out.JobID)
	writeJSON(w, out)
	return nil
}

type CollectIntervals struct {
	AvailableIntervals []string `json:"availableIntervals"`
	DefaultInterval    string   `json:"defaultInterval"`
}

var allIntervals = []string{"15m", "1h", "4h", "1d"}

func (s *MemoryStore) intervals(ctx context.Context) (CollectIntervals, error) {
	out := CollectIntervals{AvailableIntervals: append([]string(nil), allIntervals...), DefaultInterval: "1h"}
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM plugin_settings WHERE key='memory_collect'`).Scan(&raw)
	if err != nil {
		if err == pgx.ErrNoRows {
			return out, nil
		}
		return out, err
	}
	_ = json.Unmarshal(raw, &out)
	if len(out.AvailableIntervals) == 0 {
		out.AvailableIntervals = append([]string(nil), allIntervals...)
	}
	return out, nil
}

func (s *MemoryStore) GetIntervalsHTTP(w http.ResponseWriter, r *http.Request) error {
	v, err := s.intervals(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, v)
	return nil
}

func (s *MemoryStore) PutIntervalsHTTP(w http.ResponseWriter, r *http.Request) error {
	var in CollectIntervals
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	okSet := map[string]bool{}
	for _, i := range allIntervals {
		okSet[i] = true
	}
	if len(in.AvailableIntervals) == 0 {
		return bad(http.StatusUnprocessableEntity, "at least one interval is required")
	}
	for _, i := range in.AvailableIntervals {
		if !okSet[i] {
			return bad(http.StatusUnprocessableEntity, "unknown interval "+i)
		}
	}
	raw, _ := json.Marshal(in)
	if _, err := s.Pool.Exec(r.Context(), `INSERT INTO plugin_settings (key, value) VALUES ('memory_collect', $1)
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, raw); err != nil {
		return err
	}
	writeJSON(w, in)
	return nil
}

func (s *CommStore) ConsentHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	var in struct {
		Accepted bool `json:"accepted"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !in.Accepted {
		return bad(http.StatusUnprocessableEntity, "accepted must be true")
	}
	_, err := s.Pool.Exec(r.Context(), `INSERT INTO comm_settings (user_id, consent_at, consent_version) VALUES ($1, now(), '1')
		ON CONFLICT (user_id) DO UPDATE SET consent_at=COALESCE(comm_settings.consent_at, now()), consent_version='1', updated_at=now()`, uid)
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *CommStore) DeleteAllHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	var in struct {
		Confirm string `json:"confirm"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if in.Confirm != "all" {
		return bad(http.StatusBadRequest, `send {"confirm":"all"} to delete collected memory`)
	}
	err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		for _, q := range []string{
			`DELETE FROM comm_batch_reads WHERE user_id=$1`,
			`DELETE FROM comm_note_messages WHERE user_id=$1`,
			`DELETE FROM comm_note_tags WHERE user_id=$1`,
			`DELETE FROM commitments WHERE user_id=$1`,
			`DELETE FROM comm_notes WHERE user_id=$1`,
			`DELETE FROM comm_note_days WHERE user_id=$1`,
			`DELETE FROM comm_tag_days WHERE user_id=$1`,
			`DELETE FROM comm_pair_days WHERE user_id=$1`,
			`DELETE FROM comm_tag_removals WHERE user_id=$1`,
			`DELETE FROM comm_note_vectors WHERE user_id=$1`,
			`DELETE FROM comm_level_days WHERE user_id=$1`,
			`DELETE FROM comm_usage WHERE user_id=$1`,
			`DELETE FROM comm_usage_days WHERE user_id=$1`,
			`DELETE FROM comm_usage_source_days WHERE user_id=$1`,
			`DELETE FROM comm_compact_state WHERE user_id=$1`,
			`DELETE FROM comm_people WHERE user_id=$1`,
			`DELETE FROM comm_topics WHERE user_id=$1`,
			`DELETE FROM comm_tombstones WHERE user_id=$1`,
			`DELETE FROM comm_cursors WHERE user_id=$1`,
			`DELETE FROM comm_batches WHERE user_id=$1`,
			`DELETE FROM comm_skipped WHERE user_id=$1`,
			`DELETE FROM comm_meeting_audio WHERE user_id=$1`,
			`DELETE FROM comm_meetings WHERE user_id=$1`,
			`DELETE FROM memory_tasks WHERE user_id=$1`,
			`UPDATE comm_settings SET consent_at=NULL, notes_count=0, updated_at=now() WHERE user_id=$1`,
		} {
			if _, err := tx.Exec(r.Context(), q, uid); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *CommStore) ChannelsHTTP(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, map[string]any{"items": []map[string]any{{"kind": "web", "available": true, "reason": "always"}}})
	return nil
}
