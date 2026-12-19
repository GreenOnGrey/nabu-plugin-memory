package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/GreenOnGrey/nabu-plugin-memory/internal/collect"
)

// CommChoice names a model of a core model connection (the key is never sent
// to the plugin; FTR.NAB.MEM-0004 tech §3.5).
type CommChoice struct {
	ConnectionID string `json:"connectionId"`
	Model        string `json:"model"`
}

// CommDefaults are the installation defaults of the collection limits.
type CommDefaults struct {
	RunTimeoutMinutes int `json:"runTimeoutMinutes"`
	BatchThreads      int `json:"batchThreads"`
}

// CommSettings are the instance settings of the memory of communications
// (FTR.NAB.CMN-0003 R29, FTR.NAB.MEM-0004 R5). thinkingOff is only a toggle;
// the way to switch thinking off belongs to the model connection.
type CommSettings struct {
	Enabled           bool         `json:"enabled"`
	RetentionMonths   int          `json:"retentionMonths"`
	RetentionDays     int          `json:"retentionDays"`
	Model             *CommChoice  `json:"model"`
	CompactModel      *CommChoice  `json:"compactModel"`
	Embeddings        *CommChoice  `json:"embeddings"`
	MonthlyLimitUSD   float64      `json:"monthlyLimitUsd"`
	RunTimeoutMinutes *int         `json:"runTimeoutMinutes"`
	BatchThreads      *int         `json:"batchThreads"`
	Defaults          CommDefaults `json:"defaults"`
	ThinkingOff       bool         `json:"thinkingOff"`
	VectorsAvailable  bool         `json:"vectorsAvailable"`
	Semantic          bool         `json:"semantic"`
}

func defaultCommSettings() CommSettings {
	return CommSettings{Enabled: true, RetentionMonths: 12, Defaults: CommDefaults{RunTimeoutMinutes: 20, BatchThreads: 8}}
}

func (s *MemoryStore) commSettings(ctx context.Context) (CommSettings, error) {
	st := defaultCommSettings()
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM plugin_settings WHERE key='comm'`).Scan(&raw)
	if err != nil && err != pgx.ErrNoRows {
		return st, err
	}
	if err == nil {
		if err := json.Unmarshal(raw, &st); err != nil {
			return st, err
		}
	}
	if st.RetentionMonths <= 0 {
		st.RetentionMonths = 12
	}
	if st.Defaults.RunTimeoutMinutes <= 0 {
		st.Defaults.RunTimeoutMinutes = 20
	}
	if st.Defaults.BatchThreads <= 0 {
		st.Defaults.BatchThreads = 8
	}
	st.RetentionDays = st.RetentionMonths * 30
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname='vector')`).Scan(&st.VectorsAvailable); err != nil {
		return st, err
	}
	st.Semantic = st.Embeddings != nil && st.VectorsAvailable
	return st, nil
}

// GetSettingsHTTP serves GET /settings/comm.
func (s *MemoryStore) GetSettingsHTTP(w http.ResponseWriter, r *http.Request) error {
	st, err := s.commSettings(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, st)
	return nil
}

func applyChoice(raw json.RawMessage, field string, dst **CommChoice) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	if bytes.Equal(raw, []byte("null")) {
		*dst = nil
		return nil
	}
	var v CommChoice
	if err := json.Unmarshal(raw, &v); err != nil {
		return badCode(http.StatusUnprocessableEntity, "invalid_model", field+" must be an object or null")
	}
	v.ConnectionID = strings.TrimSpace(v.ConnectionID)
	v.Model = strings.TrimSpace(v.Model)
	if v.ConnectionID == "" || v.Model == "" {
		return badCode(http.StatusUnprocessableEntity, "invalid_model", field+" needs connectionId and model")
	}
	*dst = &v
	return nil
}

func applyNullableInt(raw json.RawMessage, field string, dst **int, minV, maxV int) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	if bytes.Equal(raw, []byte("null")) {
		*dst = nil
		return nil
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil || n < minV || n > maxV {
		return badCode(http.StatusUnprocessableEntity, "invalid_"+field, field+" is out of range")
	}
	*dst = &n
	return nil
}

// PatchSettingsHTTP serves PATCH /settings/comm.
func (s *MemoryStore) PatchSettingsHTTP(w http.ResponseWriter, r *http.Request) error {
	st, err := s.commSettings(r.Context())
	if err != nil {
		return err
	}
	var body map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return badCode(http.StatusBadRequest, "invalid_json", "invalid JSON body")
	}
	decodeBool := func(key string, dst *bool) error {
		raw, ok := body[key]
		if !ok {
			return nil
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			if key == "thinkingOff" {
				return badCode(http.StatusUnprocessableEntity, "invalid_thinking_off", "thinkingOff must be true or false")
			}
			return badCode(http.StatusUnprocessableEntity, "invalid_"+key, key+" must be boolean")
		}
		return nil
	}
	if err := decodeBool("enabled", &st.Enabled); err != nil {
		return err
	}
	if raw, ok := body["retentionMonths"]; ok {
		var n int
		if err := json.Unmarshal(raw, &n); err != nil || n < 1 || n > 60 {
			return badCode(http.StatusUnprocessableEntity, "invalid_retention", "retentionMonths is between 1 and 60")
		}
		st.RetentionMonths = n
		st.RetentionDays = n * 30
	}
	if raw, ok := body["monthlyLimitUsd"]; ok {
		var v float64
		if err := json.Unmarshal(raw, &v); err != nil || v < 0 {
			return badCode(http.StatusUnprocessableEntity, "invalid_limit", "monthlyLimitUsd is not negative")
		}
		st.MonthlyLimitUSD = v
	}
	if raw, ok := body["thinkingOff"]; ok {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return badCode(http.StatusUnprocessableEntity, "invalid_thinking_off", "thinkingOff must be true or false")
		}
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return badCode(http.StatusUnprocessableEntity, "invalid_thinking_off", "thinkingOff must be true or false")
		}
		st.ThinkingOff = b
	}
	if err := applyChoice(body["model"], "model", &st.Model); err != nil {
		return err
	}
	if err := applyChoice(body["compactModel"], "compactModel", &st.CompactModel); err != nil {
		return err
	}
	if err := applyChoice(body["embeddings"], "embeddings", &st.Embeddings); err != nil {
		return err
	}
	if err := applyNullableInt(body["runTimeoutMinutes"], "runTimeoutMinutes", &st.RunTimeoutMinutes, 1, 120); err != nil {
		return err
	}
	if err := applyNullableInt(body["batchThreads"], "batchThreads", &st.BatchThreads, 1, 100); err != nil {
		return err
	}
	st.RetentionDays = st.RetentionMonths * 30
	st.Semantic = st.Embeddings != nil && st.VectorsAvailable
	raw, _ := json.Marshal(st)
	if _, err := s.Pool.Exec(r.Context(), `INSERT INTO plugin_settings (key, value) VALUES ('comm', $1)
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, raw); err != nil {
		return err
	}
	writeJSON(w, st)
	return nil
}

// CommStateHTTP serves GET /comm/state (FTR.NAB.CMN-0003 tech §3.1).
func (s *CommStore) CommStateHTTP(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	uid := userID(claimsFrom(ctx))
	settings, err := (&MemoryStore{Pool: s.Pool}).commSettings(ctx)
	if err != nil {
		return err
	}
	var consentAt any
	notes, open, activeMeetings, queuedMeetings := 0, 0, 0, 0
	var compactAt *time.Time
	var taskEnabled bool
	var taskStatus string
	var pauseKind *string
	var nextRunAt *time.Time
	var taskSettings []byte
	var taskFound bool
	err = s.asUser(ctx, uid, func(tx pgx.Tx) error {
		var at any
		_ = tx.QueryRow(ctx, `SELECT consent_at FROM comm_settings WHERE user_id=$1`, uid).Scan(&at)
		consentAt = at
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM comm_notes WHERE user_id=$1`, uid).Scan(&notes); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM commitments WHERE user_id=$1 AND state='open'`, uid).Scan(&open); err != nil {
			return err
		}
		_ = tx.QueryRow(ctx, `SELECT last_at FROM comm_compact_state WHERE user_id=$1`, uid).Scan(&compactAt)
		_ = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status IN ('transcribing','summarizing')),
			count(*) FILTER (WHERE status='queued') FROM comm_meetings WHERE user_id=$1`, uid).Scan(&activeMeetings, &queuedMeetings)
		err := tx.QueryRow(ctx, `SELECT enabled, COALESCE(status,'off'), pause_kind, next_run_at, settings
			FROM memory_tasks WHERE user_id=$1 AND kind='collect'`, uid).
			Scan(&taskEnabled, &taskStatus, &pauseKind, &nextRunAt, &taskSettings)
		if err == nil {
			taskFound = true
		} else if err != pgx.ErrNoRows {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	counts := map[string]int{"notes": notes, "openCommitments": open}
	out := map[string]any{
		"allowed": settings.Enabled, "available": settings.Enabled || consentAt != nil,
		"consentAt": consentAt, "retentionMonths": settings.RetentionMonths, "retentionDays": settings.RetentionDays,
		"semantic": settings.Enabled && settings.Semantic, "sources": []any{},
		"collect":      map[string]any{"status": "off", "pauseKind": nil, "nextRunAt": nil, "backfill": nil, "budgetUsedPct": 0},
		"counts":       counts,
		"compact":      map[string]any{"lastAt": compactAt},
		"subordinates": map[string]any{"enabled": false, "count": 0},
		"meetings":     map[string]any{"enabled": false, "active": activeMeetings, "queued": queuedMeetings},
	}
	if !settings.Enabled {
		writeJSON(w, out)
		return nil
	}
	// The collection task settings drive the collect state, the chosen
	// sources and the subordinates block (FTR.NAB.CMN-0003 R13, R14).
	var taskSet struct {
		Sources []struct {
			ItemID uuid.UUID `json:"itemId"`
			Source string    `json:"source"`
		} `json:"sources"`
		Subordinates struct {
			Enabled bool              `json:"enabled"`
			People  []json.RawMessage `json:"people"`
		} `json:"subordinates"`
	}
	if taskFound && len(taskSettings) > 0 {
		_ = json.Unmarshal(taskSettings, &taskSet)
	}
	collectState := map[string]any{"status": "off", "pauseKind": nil, "nextRunAt": nil, "backfill": nil, "budgetUsedPct": 0}
	if taskFound && taskEnabled && taskStatus != "" && taskStatus != "off" {
		collectState["status"] = taskStatus
		collectState["pauseKind"] = pauseKind
		collectState["nextRunAt"] = nextRunAt
	}
	out["collect"] = collectState
	out["subordinates"] = map[string]any{"enabled": taskSet.Subordinates.Enabled, "count": len(taskSet.Subordinates.People)}
	type sourceKey struct {
		item uuid.UUID
		src  string
	}
	enabledSources := map[sourceKey]bool{}
	if taskFound && taskEnabled && taskStatus != "off" {
		for _, src := range taskSet.Sources {
			enabledSources[sourceKey{src.ItemID, src.Source}] = true
		}
	}
	sources := []map[string]any{}
	if items, err := s.coreSourcesFor(ctx, uid); err == nil {
		for _, item := range items {
			if !item.CommSource || !item.Published || item.Adapter == nil {
				continue
			}
			ad, ok := collect.Get(*item.Adapter)
			if !ok {
				continue
			}
			for _, src := range ad.Sources() {
				title := src.Title
				if title == "" {
					title = item.Title
					if title == "" {
						title = item.Name
					}
				}
				sources = append(sources, map[string]any{
					"itemId": item.ID, "source": src.Key, "title": title, "connected": item.Connected,
					"enabled": enabledSources[sourceKey{item.ID, src.Key}],
				})
			}
		}
	}
	meetingsEnabled := s.CoreURL != "" && s.Secret != "" && (settings.Model != nil || settings.CompactModel != nil)
	out["meetings"] = map[string]any{"enabled": meetingsEnabled, "active": activeMeetings, "queued": queuedMeetings}
	if meetingsEnabled {
		sources = append(sources, map[string]any{
			"itemId": uuid.Nil, "source": "meeting", "title": "Meetings", "connected": true, "enabled": true,
		})
	}
	out["sources"] = sources
	writeJSON(w, out)
	return nil
}
