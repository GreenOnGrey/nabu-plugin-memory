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

	"github.com/GreenOnGrey/nabu-plugin-memory/internal/collect"
	"github.com/jackc/pgx/v5"
)

type usageLevels struct {
	Day     int `json:"day"`
	Week    int `json:"week"`
	Month   int `json:"month"`
	Thread  int `json:"thread"`
	Meeting int `json:"meeting"`
}

func (l *usageLevels) add(level string, n int) {
	switch level {
	case "day":
		l.Day += n
	case "week":
		l.Week += n
	case "month":
		l.Month += n
	case "thread":
		l.Thread += n
	case "meeting":
		l.Meeting += n
	}
}

func parseMonth(r *http.Request) (time.Time, error) {
	month := time.Now().UTC()
	if v := r.URL.Query().Get("month"); v != "" {
		m, err := time.Parse("2006-01", v)
		if err != nil {
			return time.Time{}, badCode(http.StatusBadRequest, "invalid_month", "month is YYYY-MM")
		}
		month = m
	}
	return time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC), nil
}

type usageLastCollect struct {
	At      time.Time `json:"at"`
	Outcome string    `json:"outcome"`
}

// usageOutcomeSQL classifies a run of the collect task: the summary of a
// successful tick names busy and the rate limit, a pause names the missing
// access, a failure its class.
const usageOutcomeSQL = `CASE
	WHEN tr.status = 'failed' AND tr.error_class = 'timeout' THEN 'timeout'
	WHEN tr.status = 'failed' THEN 'error'
	WHEN tr.summary = 'busy' THEN 'busy'
	WHEN tr.summary LIKE 'rate_limited%' THEN 'rate_limited'
	WHEN tr.summary = 'paused:source_access' THEN 'source_access'
	ELSE 'ok' END`

type usageRow struct {
	UserID          uuid.UUID   `json:"userId"`
	Email           string      `json:"email"`
	Notes           int         `json:"notes"`
	Levels          usageLevels `json:"levels"`
	Runs            int         `json:"runs"`
	LastCollect     any         `json:"lastCollect"`
	CostUSD         float64     `json:"costUsd"`
	CostCollect     float64     `json:"costCollect"`
	CostCompact     float64     `json:"costCompact"`
	LimitUsedPct    int         `json:"limitUsedPct"`
	LastCompactAt   *time.Time  `json:"lastCompactAt"`
	CompactBroken   bool        `json:"compactBroken"`
	OpenCommitments int         `json:"openCommitments"`
	Meetings        int         `json:"meetings"`
	MeetingMinutes  int         `json:"meetingMinutes"`
}

// UsageHTTP serves GET /comm/usage: the numbers of the month, never the content
// (FTR.NAB.MEM-0001 R25, R26).
func (s *CommStore) UsageHTTP(w http.ResponseWriter, r *http.Request) error {
	first, err := parseMonth(r)
	if err != nil {
		return err
	}
	next := first.AddDate(0, 1, 0)
	brokenOnly := r.URL.Query().Get("broken") == "true"
	settings, err := (&MemoryStore{Pool: s.Pool}).commSettings(r.Context())
	if err != nil {
		return err
	}
	out := map[string]any{"month": first.Format("2006-01"), "monthlyLimitUsd": settings.MonthlyLimitUSD}
	var enabled, active, notes, brokenUsers, okN, failedN int
	var cost, compactCost, charsIn, charsOut float64
	var lastNight *time.Time
	err = pgxBegin(r.Context(), s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT
			(SELECT count(*) FROM memory_tasks WHERE kind='collect' AND status IN ('active','paused')),
			(SELECT count(*) FROM comm_usage WHERE month=$1 AND runs>0),
			(SELECT COALESCE(sum(notes_count),0) FROM comm_settings),
			(SELECT COALESCE(sum(cost_usd),0)::float8 FROM comm_usage WHERE month=$1),
			(SELECT COALESCE(sum(compact_cost_usd),0)::float8 FROM comm_usage WHERE month=$1),
			(SELECT COALESCE(sum(chars_in),0)::float8 FROM comm_usage_days WHERE day>=$1 AND day<$2),
			(SELECT COALESCE(sum(chars_out),0)::float8 FROM comm_usage_days WHERE day>=$1 AND day<$2),
			(SELECT COALESCE(sum(compact_ok),0) FROM comm_usage_days WHERE day>=$1 AND day<$2),
			(SELECT COALESCE(sum(compact_failed),0) FROM comm_usage_days WHERE day>=$1 AND day<$2),
			(SELECT max(last_at) FROM comm_compact_state),
			(SELECT count(*) FROM comm_compact_state WHERE failed_nights>=3)`, first, next).
			Scan(&enabled, &active, &notes, &cost, &compactCost, &charsIn, &charsOut, &okN, &failedN, &lastNight, &brokenUsers); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	compaction := map[string]any{"charsIn": int64(charsIn), "charsOut": int64(charsOut), "ratio": nil, "ok": okN, "failed": failedN,
		"lastNightAt": lastNight, "brokenUsers": brokenUsers}
	if charsOut > 0 {
		compaction["ratio"] = float64(int(charsIn/charsOut*10)) / 10
	}
	var meetCount, meetMinutes, meetFailed int
	var meetCost float64
	levels := usageLevels{}
	commitments := map[string]int{"open": 0, "closedInMonth": 0, "overdue": 0}
	outcomes := map[string]int{"ok": 0, "busy": 0, "rate_limited": 0, "source_access": 0, "timeout": 0, "error": 0}
	sources := []map[string]any{}
	titles := map[uuid.UUID]string{}
	if coreItems, err := s.coreSources(r.Context()); err == nil {
		for _, it := range coreItems {
			title := it.Title
			if title == "" {
				title = it.Name
			}
			if title != "" {
				titles[it.ID] = title
			}
		}
	}
	var items []usageRow
	err = pgxBegin(r.Context(), s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FILTER (WHERE status='ready'),
			COALESCE(sum(duration_seconds) FILTER (WHERE status='ready'),0)/60,
			COALESCE(sum(cost_usd),0)::float8, count(*) FILTER (WHERE status='failed')
			FROM comm_meetings WHERE meeting_at>=$1 AND meeting_at<$2`, first, next).Scan(&meetCount, &meetMinutes, &meetCost, &meetFailed); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `WITH last AS (SELECT max(day) AS day FROM comm_level_days WHERE day>=$1 AND day<$2)
			SELECT l.level, sum(l.records)::int FROM comm_level_days l, last WHERE l.day=last.day GROUP BY 1
			UNION ALL SELECT 'commitments_closed_month', COALESCE(sum(records),0)::int FROM comm_level_days WHERE day>=$1 AND day<$2 AND level='commitments_closed'`, first, next)
		if err != nil {
			return err
		}
		for rows.Next() {
			var level string
			var n int
			if err := rows.Scan(&level, &n); err != nil {
				rows.Close()
				return err
			}
			switch level {
			case "commitments_open":
				commitments["open"] = n
			case "commitments_overdue":
				commitments["overdue"] = n
			case "commitments_closed_month":
				commitments["closedInMonth"] = n
			default:
				levels.add(level, n)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		rows, err = tx.Query(r.Context(), `SELECT `+usageOutcomeSQL+`, count(*)
			FROM memory_task_runs tr JOIN memory_tasks t ON t.user_id=tr.user_id AND t.kind='collect'
			WHERE tr.started_at>=$1 AND tr.started_at<$2 AND tr.status<>'running' GROUP BY 1`, first, next)
		if err != nil {
			return err
		}
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				rows.Close()
				return err
			}
			outcomes[k] = n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		srows, err := tx.Query(r.Context(), `SELECT d.item_id, d.source, sum(d.messages)::int FROM comm_usage_source_days d
			WHERE d.day>=$1 AND d.day<$2 GROUP BY 1,2 ORDER BY 3 DESC`, first, next)
		if err != nil {
			return err
		}
		for srows.Next() {
			var id uuid.UUID
			var source string
			var messages int
			if err := srows.Scan(&id, &source, &messages); err != nil {
				srows.Close()
				return err
			}
			title := source
			if t := titles[id]; t != "" {
				title = t
			}
			sources = append(sources, map[string]any{"itemId": id, "source": source, "title": title, "messages": messages})
		}
		srows.Close()
		if err := srows.Err(); err != nil {
			return err
		}
		items, err = s.usageRows(r.Context(), tx, first, next, settings.MonthlyLimitUSD, brokenOnly)
		return err
	})
	if err != nil {
		return err
	}
	if len(items) > 0 {
		ids := make([]uuid.UUID, 0, len(items))
		for _, x := range items {
			ids = append(ids, x.UserID)
		}
		if emails, err := s.coreUserEmails(r.Context(), ids); err == nil {
			for i := range items {
				items[i].Email = emails[items[i].UserID]
			}
		}
	}
	if items == nil {
		items = []usageRow{}
	}
	out["enabledUsers"], out["activeUsers"], out["notes"], out["costUsd"] = enabled, active, notes, cost
	out["cost"] = map[string]float64{"collect": cost - compactCost, "compact": compactCost, "meetings": meetCost}
	out["compaction"] = compaction
	out["meetings"] = map[string]any{"count": meetCount, "minutes": meetMinutes, "costUsd": meetCost, "failed": meetFailed}
	out["levels"], out["commitments"] = levels, commitments
	out["collect"] = map[string]any{"outcomes": outcomes, "messagesBySource": sources}
	out["items"] = items
	writeJSON(w, out)
	return nil
}

func (s *CommStore) usageRows(ctx context.Context, tx pgx.Tx, first, next time.Time, limit float64, brokenOnly bool) ([]usageRow, error) {
	rows, err := tx.Query(ctx, `SELECT cs.user_id, cs.notes_count, COALESCE(cu.runs,0), COALESCE(cu.cost_usd,0)::float8,
			COALESCE(cu.compact_cost_usd,0)::float8, cc.last_at, COALESCE(cc.failed_nights,0)>=3,
			lc.at, lc.outcome
		FROM comm_settings cs
		LEFT JOIN comm_usage cu ON cu.user_id=cs.user_id AND cu.month=$1
		LEFT JOIN comm_compact_state cc ON cc.user_id=cs.user_id
		LEFT JOIN LATERAL (SELECT tr.started_at AS at, `+usageOutcomeSQL+` AS outcome
			FROM memory_task_runs tr JOIN memory_tasks t ON t.user_id=tr.user_id AND t.kind='collect'
			WHERE t.user_id=cs.user_id AND tr.status<>'running' ORDER BY tr.started_at DESC LIMIT 1) lc ON true
		WHERE (cs.notes_count>0 OR cu.runs>0 OR cc.user_id IS NOT NULL) AND (NOT $2 OR COALESCE(cc.failed_nights,0)>=3)
		ORDER BY 4 DESC, 2 DESC, cs.user_id LIMIT 500`, first, brokenOnly)
	if err != nil {
		return nil, err
	}
	items := []usageRow{}
	by := map[uuid.UUID]int{}
	for rows.Next() {
		var x usageRow
		var at *time.Time
		var outcome *string
		if err := rows.Scan(&x.UserID, &x.Notes, &x.Runs, &x.CostUSD, &x.CostCompact, &x.LastCompactAt, &x.CompactBroken, &at, &outcome); err != nil {
			rows.Close()
			return nil, err
		}
		x.CostCollect = x.CostUSD - x.CostCompact
		if limit > 0 {
			x.LimitUsedPct = int(x.CostUSD / limit * 100)
		}
		if at != nil && outcome != nil {
			x.LastCollect = &usageLastCollect{At: *at, Outcome: *outcome}
		}
		by[x.UserID] = len(items)
		items = append(items, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return items, nil
	}
	ids := make([]uuid.UUID, 0, len(items))
	for _, x := range items {
		ids = append(ids, x.UserID)
	}
	rows, err = tx.Query(ctx, `SELECT l.user_id, l.level, l.records FROM comm_level_days l
		WHERE l.user_id = ANY($3) AND l.day = (SELECT max(day) FROM comm_level_days m WHERE m.user_id = l.user_id AND m.day>=$1 AND m.day<$2)`,
		first, next, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var uid uuid.UUID
		var level string
		var n int
		if err := rows.Scan(&uid, &level, &n); err != nil {
			rows.Close()
			return nil, err
		}
		x := &items[by[uid]]
		if level == "commitments_open" {
			x.OpenCommitments = n
		} else {
			x.Levels.add(level, n)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	mrows, err := tx.Query(ctx, `SELECT user_id, count(*) FILTER (WHERE status='ready'),
			COALESCE(sum(duration_seconds) FILTER (WHERE status='ready'),0)/60
		FROM comm_meetings WHERE user_id = ANY($1) AND meeting_at>=$2 AND meeting_at<$3 GROUP BY user_id`, ids, first, next)
	if err != nil {
		return nil, err
	}
	for mrows.Next() {
		var uid uuid.UUID
		var n, minutes int
		if err := mrows.Scan(&uid, &n, &minutes); err != nil {
			mrows.Close()
			return nil, err
		}
		if i, ok := by[uid]; ok {
			items[i].Meetings, items[i].MeetingMinutes = n, minutes
		}
	}
	mrows.Close()
	return items, mrows.Err()
}

// coreUserEmails resolves the addresses of users from the core for the table
// of usage (the plugin database has no users table).
func (s *CommStore) coreUserEmails(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	if s.CoreURL == "" || s.Secret == "" {
		return out, badCode(http.StatusServiceUnavailable, "core_api_unavailable", "core API is not configured")
	}
	body, _ := json.Marshal(map[string]any{"userIds": ids})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(s.CoreURL, "/")+"/internal/v1/plugins/memory/users/emails", bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return out, badCode(http.StatusBadGateway, "core_api_unavailable", "core API: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return out, badCode(http.StatusBadGateway, "core_api_error", fmt.Sprintf("core API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
	}
	var answer struct {
		Emails map[string]string `json:"emails"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return out, badCode(http.StatusBadGateway, "core_api_error", "core API returned invalid JSON")
	}
	for rawID, email := range answer.Emails {
		if id, err := uuid.Parse(rawID); err == nil {
			out[id] = email
		}
	}
	return out, nil
}

// UsageDailyHTTP serves GET /comm/usage/daily: one row per day of the month.
func (s *CommStore) UsageDailyHTTP(w http.ResponseWriter, r *http.Request) error {
	first, err := parseMonth(r)
	if err != nil {
		return err
	}
	next := first.AddDate(0, 1, 0)
	var user *uuid.UUID
	if v := r.URL.Query().Get("user"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return bad(http.StatusBadRequest, "invalid user")
		}
		user = &id
	}
	days := []map[string]any{}
	for d := first; d.Before(next); d = d.AddDate(0, 0, 1) {
		days = append(days, map[string]any{"day": d.Format(time.DateOnly), "costCollect": 0.0, "costCompact": 0.0,
			"messages": 0, "created": 0, "levels": usageLevels{}, "meetings": map[string]int{"records": 0, "minutes": 0}})
	}
	index := map[string]int{}
	for i, d := range days {
		index[d["day"].(string)] = i
	}
	err = pgxBegin(r.Context(), s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `SELECT day, sum(cost_collect)::float8, sum(cost_compact)::float8, sum(created)::int
			FROM comm_usage_days WHERE day>=$1 AND day<$2 AND ($3::uuid IS NULL OR user_id=$3) GROUP BY 1`, first, next, user)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d time.Time
			var cc, ck float64
			var created int
			if err := rows.Scan(&d, &cc, &ck, &created); err != nil {
				rows.Close()
				return err
			}
			if i, ok := index[d.Format(time.DateOnly)]; ok {
				days[i]["costCollect"], days[i]["costCompact"], days[i]["created"] = cc, ck, created
			}
		}
		rows.Close()
		rows, err = tx.Query(r.Context(), `SELECT day, sum(messages)::int FROM comm_usage_source_days
			WHERE day>=$1 AND day<$2 AND ($3::uuid IS NULL OR user_id=$3) GROUP BY 1`, first, next, user)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d time.Time
			var n int
			if err := rows.Scan(&d, &n); err != nil {
				rows.Close()
				return err
			}
			if i, ok := index[d.Format(time.DateOnly)]; ok {
				days[i]["messages"] = n
			}
		}
		rows.Close()
		rows, err = tx.Query(r.Context(), `SELECT day, level, sum(records)::int FROM comm_level_days
			WHERE day>=$1 AND day<$2 AND ($3::uuid IS NULL OR user_id=$3) AND level IN ('day','week','month','thread') GROUP BY 1,2`, first, next, user)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d time.Time
			var level string
			var n int
			if err := rows.Scan(&d, &level, &n); err != nil {
				rows.Close()
				return err
			}
			if i, ok := index[d.Format(time.DateOnly)]; ok {
				l := days[i]["levels"].(usageLevels)
				l.add(level, n)
				days[i]["levels"] = l
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		mrows, err := tx.Query(r.Context(), `SELECT (meeting_at AT TIME ZONE 'UTC')::date, count(*) FILTER (WHERE status='ready'),
				COALESCE(sum(duration_seconds) FILTER (WHERE status='ready'),0)/60
			FROM comm_meetings WHERE meeting_at>=$1 AND meeting_at<$2 AND ($3::uuid IS NULL OR user_id=$3) GROUP BY 1`, first, next, user)
		if err != nil {
			return err
		}
		for mrows.Next() {
			var d time.Time
			var n, minutes int
			if err := mrows.Scan(&d, &n, &minutes); err != nil {
				mrows.Close()
				return err
			}
			if i, ok := index[d.Format(time.DateOnly)]; ok {
				days[i]["meetings"] = map[string]int{"records": n, "minutes": minutes}
			}
		}
		mrows.Close()
		return mrows.Err()
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"days": days})
	return nil
}

// sourceItem is a catalog MCP server as the administration of communications
// shows it.
type sourceItem struct {
	ID          uuid.UUID        `json:"id"`
	Name        string           `json:"name"`
	Title       string           `json:"title"`
	Mode        string           `json:"mode"`
	Adapter     *string          `json:"adapter"`
	CommSource  bool             `json:"commSource"`
	Published   bool             `json:"published"`
	Connected   bool             `json:"connected,omitempty"`
	Tools       []string         `json:"tools,omitempty"`
	CommSources []collect.Source `json:"commSources"`
}

func (s *CommStore) coreSources(ctx context.Context) ([]sourceItem, error) {
	return s.coreSourcesFor(ctx, uuid.Nil)
}

func (s *CommStore) coreSourcesFor(ctx context.Context, uid uuid.UUID) ([]sourceItem, error) {
	if s.CoreURL == "" || s.Secret == "" {
		return nil, badCode(http.StatusServiceUnavailable, "core_api_unavailable", "core catalog API is not configured")
	}
	url := strings.TrimRight(s.CoreURL, "/") + "/internal/v1/plugins/memory/sources"
	if uid != uuid.Nil {
		url += "?userId=" + uid.String()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Secret)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, badCode(http.StatusBadGateway, "core_api_unavailable", "core catalog API: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, badCode(http.StatusBadGateway, "core_api_error", fmt.Sprintf("core catalog API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
	}
	var out struct {
		Items []sourceItem `json:"items"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, badCode(http.StatusBadGateway, "core_api_error", "core catalog API returned invalid JSON")
	}
	return out.Items, nil
}

// AdminSourcesHTTP lists the core MCP catalog sources of communications
// (FTR.NAB.MEM-0004 R9). The adapters belong to the plugin; the catalog items
// stay in the core.
func (s *CommStore) AdminSourcesHTTP(w http.ResponseWriter, r *http.Request) error {
	items, err := s.coreSources(r.Context())
	if err != nil {
		return err
	}
	for i := range items {
		items[i].CommSources = []collect.Source{}
		if items[i].Adapter == nil {
			continue
		}
		ad, ok := collect.Get(*items[i].Adapter)
		if !ok {
			continue
		}
		for _, src := range ad.Sources() {
			if src.Title == "" {
				src.Title = items[i].Title
				if src.Title == "" {
					src.Title = items[i].Name
				}
			}
			items[i].CommSources = append(items[i].CommSources, src)
		}
	}
	writeJSON(w, map[string]any{"items": items, "adapters": collect.Kinds()})
	return nil
}

// PatchAdminSourceHTTP marks a catalog item as a source of communications
// (FTR.NAB.MEM-0004 R9): the adapter is checked against the plugin adapters
// and the item tools, then the core catalog stores the choice.
func (s *CommStore) PatchAdminSourceHTTP(w http.ResponseWriter, r *http.Request) error {
	if s.CoreURL == "" || s.Secret == "" {
		return badCode(http.StatusServiceUnavailable, "core_api_unavailable", "core catalog API is not configured")
	}
	var in struct {
		Adapter    *string `json:"adapter"`
		CommSource *bool   `json:"commSource"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	if in.Adapter != nil && *in.Adapter != "" {
		if _, ok := collect.Get(*in.Adapter); !ok {
			return badCode(http.StatusConflict, "comm_adapter_missing", "there is no adapter "+*in.Adapter+" for sources of communications")
		}
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "id is a UUID")
	}
	items, err := s.coreSources(r.Context())
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID != id {
			continue
		}
		adapter := item.Adapter
		if in.Adapter != nil {
			adapter = in.Adapter
			if *adapter == "" {
				adapter = nil
			}
		}
		marked := item.CommSource
		if in.CommSource != nil {
			marked = *in.CommSource
		}
		if marked && (adapter == nil || item.Mode != "personal") {
			return badCode(http.StatusConflict, "comm_adapter_missing", "only a personal MCP server with an adapter can be a source of communications")
		}
		if marked && adapter != nil && len(item.Tools) > 0 {
			ad, _ := collect.Get(*adapter)
			if err := ad.CheckTools(item.Tools); err != nil {
				return badCode(http.StatusConflict, "comm_source_tools_missing", "the server cannot be a source of communications: "+err.Error())
			}
		}
		break
	}
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPatch, strings.TrimRight(s.CoreURL, "/")+"/internal/v1/plugins/memory/sources/"+chi.URLParam(r, "id"), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.Secret)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return badCode(http.StatusBadGateway, "core_api_unavailable", "core catalog API: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return badCode(http.StatusBadGateway, "core_api_error", fmt.Sprintf("core catalog API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

var _ = context.Background
