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

// jobCapture buffers the response of a job run so its result can be recorded
// as the last run of the memory task before the answer goes to the core.
type jobCapture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newJobCapture() *jobCapture {
	return &jobCapture{header: make(http.Header)}
}

func (c *jobCapture) Header() http.Header { return c.header }

func (c *jobCapture) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}

func (c *jobCapture) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.body.Write(p)
}

func (c *jobCapture) copyTo(w http.ResponseWriter) {
	for k, v := range c.header {
		w.Header()[k] = v
	}
	status := c.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(c.body.Bytes())
}

// JobHTTP runs one scheduled plugin job (FTR.NAB.PLG-0001 R6, FTR.NAB.MEM-0004 R4).
func (s *Server) JobHTTP(w http.ResponseWriter, r *http.Request) error {
	var in jobRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	kind := chi.URLParam(r, "kind")
	var run *memoryTaskRun
	if in.UserID != nil && *in.UserID != uuid.Nil {
		run = s.startMemoryTaskRun(r.Context(), *in.UserID, in)
	}
	capture := newJobCapture()
	err := s.dispatchJob(capture, r, kind, in)
	if run != nil {
		ctx := context.WithoutCancel(r.Context())
		if err != nil {
			s.finishMemoryTaskRun(ctx, *run, false, "", err.Error())
		} else if capture.status >= 400 {
			s.finishMemoryTaskRun(ctx, *run, false, "", strings.TrimSpace(capture.body.String()))
		} else {
			s.finishMemoryTaskRun(ctx, *run, true, jobRunSummary(kind, capture.body.Bytes()), "")
		}
	}
	if err != nil {
		return err
	}
	capture.copyTo(w)
	return nil
}

func (s *Server) dispatchJob(w http.ResponseWriter, r *http.Request, kind string, in jobRequest) error {
	switch kind {
	case "memory.collect":
		if in.UserID == nil || *in.UserID == uuid.Nil {
			return bad(http.StatusUnprocessableEntity, "userId is required for memory.collect")
		}
		batches, threads, err := s.comm.tickCollection(r.Context(), *in.UserID)
		if err != nil {
			return bad(http.StatusBadGateway, "collection: "+err.Error())
		}
		notes, commitments, messages, err := s.comm.processQueuedCollection(r.Context(), *in.UserID, 10)
		if err != nil {
			return bad(http.StatusBadGateway, "collection processing: "+err.Error())
		}
		writeJSON(w, map[string]any{"result": "ok", "batches": batches, "threads": threads, "messages": messages, "notes": notes, "commitments": commitments})
		return nil
	case "memory.embed":
		return s.runEmbedJob(w, r, in)
	case "memory.digest":
		return s.runDigestJob(w, r, in)
	case "memory.compact":
		return s.runCompactJob(w, r, in)
	case "memory.cleanup":
		purged, err := s.comm.Purge(r.Context())
		if err != nil {
			return bad(http.StatusBadGateway, "cleanup: "+err.Error())
		}
		writeJSON(w, map[string]any{"result": "ok", "notes": purged.Notes, "people": purged.People, "topics": purged.Topics})
		return nil
	case "memory.levels":
		if err := s.comm.SnapshotLevels(r.Context()); err != nil {
			return bad(http.StatusBadGateway, "levels: "+err.Error())
		}
		writeJSON(w, map[string]any{"result": "ok"})
		return nil
	case "memory.review":
		return s.runReviewJob(w, r, in)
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

type noteForEmbed struct {
	uid  uuid.UUID
	id   uuid.UUID
	text string
}

// runEmbedJob computes vectors for the notes of the current embeddings model
// through the core model gateway (FTR.NAB.MEM-0004 tech §3.5).
func (s *Server) runEmbedJob(w http.ResponseWriter, r *http.Request, in jobRequest) error {
	ctx := r.Context()
	settings, err := (&MemoryStore{Pool: s.pool}).commSettings(ctx)
	if err != nil {
		return err
	}
	if settings.Embeddings == nil || settings.Embeddings.ConnectionID == "" || settings.Embeddings.Model == "" {
		writeJSON(w, map[string]any{"result": "ok", "embedded": 0, "skipped": "embeddings_not_configured"})
		return nil
	}
	if !settings.VectorsAvailable {
		writeJSON(w, map[string]any{"result": "ok", "embedded": 0, "skipped": "vectors_unavailable"})
		return nil
	}
	limit := 64
	if len(in.Payload) > 0 {
		var p struct {
			Limit int `json:"limit"`
		}
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return bad(http.StatusBadRequest, "payload is invalid JSON")
		}
		if p.Limit > 0 {
			limit = p.Limit
		}
	}
	if limit > 250 {
		limit = 250
	}
	model := settings.Embeddings.Model
	items := []noteForEmbed{}
	err = pgxBegin(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT n.user_id, n.id, n.title || ' ' || n.summary
			FROM comm_notes n
			LEFT JOIN comm_note_vectors v ON v.user_id=n.user_id AND v.note_id=n.id
			WHERE (v.note_id IS NULL OR v.model <> $1 OR v.embedded_at < n.updated_at)
			AND ($3::uuid IS NULL OR n.user_id=$3)
			ORDER BY n.updated_at LIMIT $2`, model, limit, in.UserID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x noteForEmbed
			if err := rows.Scan(&x.uid, &x.id, &x.text); err != nil {
				return err
			}
			items = append(items, x)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	if len(items) == 0 {
		writeJSON(w, map[string]any{"result": "ok", "embedded": 0, "model": model})
		return nil
	}
	type embedBatch struct {
		uid   uuid.UUID
		items []noteForEmbed
		texts []string
	}
	type embeddedNote struct {
		item  noteForEmbed
		vec   []float32
		model string
	}
	var batches []*embedBatch
	byUser := map[uuid.UUID]*embedBatch{}
	for _, it := range items {
		b := byUser[it.uid]
		if b == nil {
			b = &embedBatch{uid: it.uid}
			byUser[it.uid] = b
			batches = append(batches, b)
		}
		text := it.text
		if r := []rune(text); len(r) > 6000 {
			text = string(r[:6000])
		}
		b.items = append(b.items, it)
		b.texts = append(b.texts, text)
	}
	embedded := make([]embeddedNote, 0, len(items))
	for _, b := range batches {
		ans, err := s.coreEmbeddings(ctx, settings.Embeddings.ConnectionID, model, settings.ThinkingOff, b.uid.String(), b.texts)
		if err != nil {
			return err
		}
		embeddedModel := ans.Model
		if embeddedModel == "" {
			embeddedModel = model
		}
		for i, it := range b.items {
			embedded = append(embedded, embeddedNote{item: it, vec: ans.Embeddings[i], model: embeddedModel})
		}
	}
	err = pgxBegin(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		for _, e := range embedded {
			if _, err := tx.Exec(ctx, `INSERT INTO comm_note_vectors (user_id, note_id, model, embedding, embedded_at)
				SELECT n.user_id, n.id, $3, $4::halfvec, now() FROM comm_notes n WHERE n.user_id=$1 AND n.id=$2
				ON CONFLICT (user_id, note_id) DO UPDATE SET model=EXCLUDED.model, embedding=EXCLUDED.embedding, embedded_at=now()`,
				e.item.uid, e.item.id, e.model, vectorLiteral(e.vec)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"result": "ok", "embedded": len(embedded), "model": model})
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
			"comm_usage", "comm_compact_state", "comm_meeting_audio", "comm_meetings",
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
