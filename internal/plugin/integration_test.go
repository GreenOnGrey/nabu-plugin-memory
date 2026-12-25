package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GreenOnGrey/nabu-plugin-memory/internal/collect"
)

func TestMemoryHTTPAndMCP(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	other := uuid.New()
	tok := env.token(uid)
	otherTok := env.token(other)

	if status, _ := env.request(http.MethodGet, "/memories", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status %d", status)
	}
	status, rec := env.json(http.MethodPost, "/memories", tok, map[string]any{"text": "prefers dark mode", "pinned": true})
	mustStatus(t, status, http.StatusOK, []byte(""))
	id, _ := rec["id"].(string)
	if id == "" {
		t.Fatalf("created record: %+v", rec)
	}
	status, list := env.json(http.MethodGet, "/memories?q=dark", tok, nil)
	if status != http.StatusOK || len(list["items"].([]any)) != 1 {
		t.Fatalf("list: %d %+v", status, list)
	}
	if status, _ := env.request(http.MethodGet, "/memories", otherTok, nil); status != http.StatusOK {
		t.Fatalf("other list status %d", status)
	}
	_, otherList := env.json(http.MethodGet, "/memories", otherTok, nil)
	if len(otherList["items"].([]any)) != 0 {
		t.Fatalf("user isolation: %+v", otherList)
	}
	if status, _ := env.request(http.MethodPatch, "/memories/"+id, otherTok, map[string]any{"pinned": false}); status != http.StatusNotFound {
		t.Fatalf("other patch status %d", status)
	}
	if status, _ := env.request(http.MethodDelete, "/memories/"+id, otherTok, nil); status != http.StatusNotFound {
		t.Fatalf("other delete status %d", status)
	}

	// MCP: tools/list, memory_save, memory_search, memory_delete.
	mcp := func(method string, params any) map[string]any {
		t.Helper()
		status, out := env.json(http.MethodPost, "/mcp", tok, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if status != http.StatusOK {
			t.Fatalf("mcp %s status %d", method, status)
		}
		return out
	}
	tools := mcp("tools/list", map[string]any{})
	res := tools["result"].(map[string]any)["tools"].([]any)
	if len(res) != 3 {
		t.Fatalf("tools: %+v", res)
	}
	save := mcp("tools/call", map[string]any{"name": "memory_save", "arguments": map[string]any{"text": "agent fact"}})
	if save["result"].(map[string]any)["isError"].(bool) {
		t.Fatalf("save: %+v", save)
	}
	search := mcp("tools/call", map[string]any{"name": "memory_search", "arguments": map[string]any{"query": "agent"}})
	text := search["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "agent fact") {
		t.Fatalf("search: %q", text)
	}
	_, saved := env.json(http.MethodGet, "/memories?q=agent", tok, nil)
	items := saved["items"].([]any)
	agentID := items[0].(map[string]any)["id"].(string)
	del := mcp("tools/call", map[string]any{"name": "memory_delete", "arguments": map[string]any{"id": agentID}})
	if del["result"].(map[string]any)["isError"].(bool) {
		t.Fatalf("delete: %+v", del)
	}
	if status, _ := env.request(http.MethodDelete, "/memories", tok, map[string]any{"confirm": "wrong"}); status != http.StatusBadRequest {
		t.Fatalf("clear without confirm status %d", status)
	}
	if status, _ := env.request(http.MethodDelete, "/memories", tok, map[string]any{"confirm": "all"}); status != http.StatusNoContent {
		t.Fatalf("clear status %d", status)
	}
}

func TestCommSettingsStateAndTasks(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	tok := env.token(uid)

	status, st := env.json(http.MethodGet, "/settings/comm", tok, nil)
	if status != http.StatusOK {
		t.Fatalf("get settings: %d", status)
	}
	if st["enabled"] != true || st["retentionMonths"].(float64) != 12 || st["thinkingOff"] != false {
		t.Fatalf("defaults: %+v", st)
	}
	if st["defaults"].(map[string]any)["runTimeoutMinutes"].(float64) != 20 {
		t.Fatalf("defaults block: %+v", st["defaults"])
	}
	if st["vectorsAvailable"] != true {
		t.Fatalf("vector extension must be available after migrations: %+v", st)
	}
	status, st = env.json(http.MethodPatch, "/settings/comm", tok, map[string]any{
		"thinkingOff": true, "retentionMonths": 6, "monthlyLimitUsd": 10,
		"model":             map[string]any{"connectionId": "c1", "model": "m1"},
		"embeddings":        map[string]any{"connectionId": "c2", "model": "e2"},
		"runTimeoutMinutes": 15, "batchThreads": 4,
	})
	if status != http.StatusOK || st["thinkingOff"] != true || st["retentionDays"].(float64) != 180 || st["semantic"] != true {
		t.Fatalf("patched settings: %d %+v", status, st)
	}
	status, errOut := env.json(http.MethodPatch, "/settings/comm", tok, map[string]any{"thinkingOff": "chat-template"})
	if status != http.StatusUnprocessableEntity || errOut["error"].(map[string]any)["code"] != "invalid_thinking_off" {
		t.Fatalf("old enum must be refused: %d %+v", status, errOut)
	}
	if status, _ := env.request(http.MethodPatch, "/settings/comm", tok, map[string]any{"retentionMonths": 61}); status != http.StatusUnprocessableEntity {
		t.Fatalf("retention range status %d", status)
	}
	status, st = env.json(http.MethodPatch, "/settings/comm", tok, map[string]any{"model": nil, "embeddings": nil, "runTimeoutMinutes": nil})
	if status != http.StatusOK || st["model"] != nil || st["embeddings"] != nil || st["runTimeoutMinutes"] != nil || st["semantic"] != false {
		t.Fatalf("clearing nullable fields: %d %+v", status, st)
	}

	// Memory collect intervals: user route and admin alias.
	status, iv := env.json(http.MethodGet, "/settings/memory-collect", tok, nil)
	if status != http.StatusOK || iv["defaultInterval"] != "1h" {
		t.Fatalf("intervals: %d %+v", status, iv)
	}
	status, iv = env.json(http.MethodPut, "/settings/memory-collect", tok, map[string]any{
		"availableIntervals": []string{"15m", "4h"}, "defaultInterval": "4h"})
	if status != http.StatusOK || iv["defaultInterval"] != "4h" {
		t.Fatalf("put intervals: %d %+v", status, iv)
	}
	if status, _ := env.request(http.MethodPut, "/settings/memory-collect", tok, map[string]any{
		"availableIntervals": []string{"5m"}, "defaultInterval": "5m"}); status != http.StatusUnprocessableEntity {
		t.Fatalf("unknown interval status %d", status)
	}

	// Consent and state.
	if status, _ := env.request(http.MethodPut, "/comm/consent", tok, map[string]any{"accepted": false}); status != http.StatusUnprocessableEntity {
		t.Fatalf("consent false status %d", status)
	}
	if status, _ := env.request(http.MethodPut, "/comm/consent", tok, map[string]any{"accepted": true}); status != http.StatusNoContent {
		t.Fatalf("consent status %d", status)
	}
	status, state := env.json(http.MethodGet, "/comm/state", tok, nil)
	if status != http.StatusOK || state["consentAt"] == nil || state["allowed"] != true {
		t.Fatalf("state: %d %+v", status, state)
	}

	// Memory tasks.
	status, tasks := env.json(http.MethodGet, "/memory-tasks", tok, nil)
	if status != http.StatusOK || len(tasks["items"].([]any)) != 3 {
		t.Fatalf("tasks: %d %+v", status, tasks)
	}
	collect := tasks["items"].([]any)[0].(map[string]any)
	if settings := collect["settings"].(map[string]any); settings["interval"] != "4h" {
		t.Fatalf("new collect default interval: %+v", collect)
	}
	status, task := env.json(http.MethodPatch, "/memory-tasks/collect", tok, map[string]any{
		"enabled": true, "settings": map[string]any{"interval": "4h"}})
	if status != http.StatusOK || task["status"] != "active" || task["enabled"] != true {
		t.Fatalf("patch task: %d %+v", status, task)
	}
	if status, _ := env.request(http.MethodPatch, "/memory-tasks/unknown", tok, map[string]any{"enabled": true}); status != http.StatusNotFound {
		t.Fatalf("unknown task status %d", status)
	}
}

func TestCollectIntervalsMigrateExistingTasks(t *testing.T) {
	var mu sync.Mutex
	patches := map[string]map[string]any{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || !strings.HasPrefix(r.URL.Path, "/internal/v1/plugins/memory/jobs/") {
			t.Errorf("unexpected core call: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		id := strings.TrimPrefix(r.URL.Path, "/internal/v1/plugins/memory/jobs/")
		mu.Lock()
		patches[id] = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid15, uid1d, uidUnknown, uidOff := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	job15, job1d, jobUnknown, jobOff := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, status, settings, job_id) VALUES
		($1,'collect',true,'active','{"interval":"15m","roundTheClock":true}',$5),
		($2,'collect',true,'active','{"interval":"1d"}',$6),
		($3,'collect',true,'active','{"interval":"7m"}',$7),
		($4,'collect',false,'off','{"interval":"15m"}',$8)`, uid15, uid1d, uidUnknown, uidOff, job15, job1d, jobUnknown, jobOff)
	tok := env.token(uuid.New())

	status, out := env.json(http.MethodPut, "/settings/memory-collect", tok, map[string]any{
		"availableIntervals": []string{"1h", "4h"}, "defaultInterval": "4h"})
	if status != http.StatusOK || out["defaultInterval"] != "4h" {
		t.Fatalf("put intervals: %d %+v", status, out)
	}
	intervalOf := func(uid uuid.UUID) (string, map[string]any) {
		t.Helper()
		var raw []byte
		if err := env.pool.QueryRow(context.Background(), `SELECT settings FROM memory_tasks WHERE user_id=$1 AND kind='collect'`, uid).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var settings map[string]any
		if err := json.Unmarshal(raw, &settings); err != nil {
			t.Fatal(err)
		}
		interval, _ := settings["interval"].(string)
		return interval, settings
	}
	checks := map[uuid.UUID]string{uid15: "1h", uid1d: "4h", uidUnknown: "4h", uidOff: "1h"}
	for uid, want := range checks {
		if got, settings := intervalOf(uid); got != want {
			t.Fatalf("task %s interval = %q, want %q (%v)", uid, got, want, settings)
		}
	}
	if _, settings := intervalOf(uid15); settings["roundTheClock"] != true {
		t.Fatalf("settings were not preserved: %+v", settings)
	}
	mu.Lock()
	gotPatches := len(patches)
	p15, p1d, pUnknown, pOff := patches[job15.String()], patches[job1d.String()], patches[jobUnknown.String()], patches[jobOff.String()]
	mu.Unlock()
	if gotPatches != 4 {
		t.Fatalf("core job patches = %d, want 4: %+v", gotPatches, patches)
	}
	for id, wantSchedule := range map[string]string{job15.String(): "0 * * * *", job1d.String(): "0 */4 * * *", jobUnknown.String(): "0 */4 * * *", jobOff.String(): "0 * * * *"} {
		var body map[string]any
		switch id {
		case job15.String():
			body = p15
		case job1d.String():
			body = p1d
		case jobOff.String():
			body = pOff
		default:
			body = pUnknown
		}
		if body == nil || body["schedule"] != wantSchedule || body["state"] != nil {
			t.Fatalf("job %s patch = %+v, want schedule %q without state change", id, body, wantSchedule)
		}
	}

	// The removed interval cannot be selected by a user, and the default must
	// belong to the available set.
	if status, errOut := env.json(http.MethodPatch, "/memory-tasks/collect", env.token(uid15), map[string]any{
		"enabled": true, "settings": map[string]any{"interval": "15m"}}); status != http.StatusUnprocessableEntity ||
		errOut["error"].(map[string]any)["code"] != "invalid_interval" {
		t.Fatalf("unavailable interval patch: %d %+v", status, errOut)
	}
	if status, errOut := env.json(http.MethodPut, "/settings/memory-collect", tok, map[string]any{
		"availableIntervals": []string{"1h", "4h"}, "defaultInterval": "1d"}); status != http.StatusUnprocessableEntity ||
		errOut["error"].(map[string]any)["code"] != "invalid_interval" {
		t.Fatalf("default outside available: %d %+v", status, errOut)
	}

	// Settings saved before this version (or a task imported later) converge
	// on the next reconciliation tick without another admin save.
	uidReconcile, jobReconcile := uuid.New(), uuid.New()
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, status, settings, job_id)
		VALUES ($1,'collect',true,'active','{"interval":"15m"}',$2)`, uidReconcile, jobReconcile)
	mustExec(t, env.pool, `UPDATE plugin_settings SET value='{"availableIntervals":["1h"],"defaultInterval":"1h"}' WHERE key='memory_collect'`)
	mu.Lock()
	patches = map[string]map[string]any{}
	mu.Unlock()
	NewServer(env.cfg, env.pool).reconcileCollectIntervals(context.Background())
	if got, _ := intervalOf(uidReconcile); got != "1h" {
		t.Fatalf("reconciled task interval = %q, want 1h", got)
	}
	mu.Lock()
	body := patches[jobReconcile.String()]
	mu.Unlock()
	if body == nil || body["schedule"] != "0 * * * *" || body["state"] != nil {
		t.Fatalf("reconciled job patch = %+v", body)
	}
}

func TestCommNotesCommitmentsTopicsAndMeetings(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	other := uuid.New()
	tok := env.token(uid)
	otherTok := env.token(other)

	note1 := insertNote(t, env.pool, uid, "Project alpha", "alpha summary")
	note2 := insertNote(t, env.pool, uid, "Project beta", "beta summary")
	insertNote(t, env.pool, other, "Other note", "not visible")
	status, list := env.json(http.MethodGet, "/comm/notes", tok, nil)
	if status != http.StatusOK || len(list["items"].([]any)) != 2 {
		t.Fatalf("notes list: %d %+v", status, list)
	}
	if status, _ := env.request(http.MethodGet, "/comm/notes/"+note1.String(), otherTok, nil); status != http.StatusNotFound {
		t.Fatalf("other note get status %d", status)
	}
	status, note := env.json(http.MethodPatch, "/comm/notes/"+note1.String(), tok, map[string]any{"title": "Project alpha 2", "summary": "edited"})
	if status != http.StatusOK || note["title"] != "Project alpha 2" || note["userEdited"] != true {
		t.Fatalf("patch note: %d %+v", status, note)
	}
	var commitmentID uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `INSERT INTO commitments (user_id, note_id, text, direction, origin)
		VALUES ($1,$2,'Send the report','mine','collected') RETURNING id`, uid, note1).Scan(&commitmentID); err != nil {
		t.Fatalf("insert commitment: %v", err)
	}
	status, cms := env.json(http.MethodGet, "/commitments?state=all", tok, nil)
	if status != http.StatusOK || len(cms["items"].([]any)) != 1 {
		t.Fatalf("commitments: %d %+v", status, cms)
	}
	status, cm := env.json(http.MethodPatch, "/commitments/"+commitmentID.String(), tok, map[string]any{"state": "done"})
	if status != http.StatusOK || cm["state"] != "done" || cm["closedBy"] != "user" {
		t.Fatalf("patch commitment: %d %+v", status, cm)
	}
	if status, _ := env.request(http.MethodDelete, "/comm/notes/"+note2.String(), tok, nil); status != http.StatusNoContent {
		t.Fatalf("delete note status %d", status)
	}
	var tombstones int
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_tombstones WHERE user_id=$1`, uid).Scan(&tombstones); err != nil || tombstones != 1 {
		t.Fatalf("tombstones: %d %v", tombstones, err)
	}

	// People.
	status, person := env.json(http.MethodPost, "/comm/people", tok, map[string]any{"name": "Alice", "email": "Alice@Example.com"})
	if status != http.StatusCreated || person["email"] != "alice@example.com" || person["kind"] != "person" {
		t.Fatalf("create person: %d %+v", status, person)
	}
	// FTR.NAB.MEM-0004 R1: search by part of a Cyrillic name folds case and «ё».
	if status, _ := env.request(http.MethodPost, "/comm/people", tok, map[string]any{"name": "Паша Сухотерин"}); status != http.StatusCreated {
		t.Fatalf("cyrillic person status %d", status)
	}
	status, searchPeople := env.json(http.MethodGet, "/comm/people?q=%D1%81%D1%83%D1%85%D0%BE", tok, nil)
	if status != http.StatusOK || len(searchPeople["items"].([]any)) != 1 || searchPeople["items"].([]any)[0].(map[string]any)["label"] != "Паша Сухотерин" {
		t.Fatalf("cyrillic person search: %d %+v", status, searchPeople)
	}
	cyrNote := insertNote(t, env.pool, uid, "Проект Альфа", "Обсудили запуск")
	status, searchNotes := env.json(http.MethodGet, "/comm/notes?q=%D0%BF%D1%80%D0%BE%D0%B5%D0%BA%D1%82", tok, nil)
	if status != http.StatusOK || len(searchNotes["items"].([]any)) != 1 || searchNotes["items"].([]any)[0].(map[string]any)["id"] != cyrNote.String() {
		t.Fatalf("cyrillic note search: %d %+v", status, searchNotes)
	}
	status, people := env.json(http.MethodGet, "/comm/people?hasEmail=true", tok, nil)
	if status != http.StatusOK || len(people["items"].([]any)) != 1 {
		t.Fatalf("people list: %d %+v", status, people)
	}
	// A filter link names the tag by id: the chosen person may be outside the first page of the list.
	status, byID := env.json(http.MethodGet, "/comm/people?id="+person["id"].(string), tok, nil)
	if status != http.StatusOK || len(byID["items"].([]any)) != 1 || byID["items"].([]any)[0].(map[string]any)["label"] != "Alice" {
		t.Fatalf("person by id: %d %+v", status, byID)
	}
	if status, _ := env.request(http.MethodPost, "/comm/people", tok, map[string]any{}); status != http.StatusUnprocessableEntity {
		t.Fatalf("empty person status %d", status)
	}

	// Topics: rename, conflict, merge, delete.
	var topic1, topic2 uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `INSERT INTO comm_topics (user_id, name, name_key) VALUES ($1,'Alpha','alpha') RETURNING id`, uid).Scan(&topic1); err != nil {
		t.Fatal(err)
	}
	if err := env.pool.QueryRow(context.Background(), `INSERT INTO comm_topics (user_id, name, name_key) VALUES ($1,'Beta','beta') RETURNING id`, uid).Scan(&topic2); err != nil {
		t.Fatal(err)
	}
	insertNoteTags := func(note, topic uuid.UUID) {
		mustExec(t, env.pool, `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id) VALUES ($1,$2,'topic',$3)`, uid, note, topic)
	}
	insertNoteTags(note1, topic1)
	if status, _ := env.request(http.MethodPatch, "/comm/topics/"+topic1.String(), tok, map[string]any{"name": "Beta"}); status != http.StatusConflict {
		t.Fatalf("rename conflict status %d", status)
	}
	if status, _ := env.request(http.MethodPatch, "/comm/topics/"+topic1.String(), tok, map[string]any{"name": "Gamma"}); status != http.StatusNoContent {
		t.Fatalf("rename status %d", status)
	}
	if status, _ := env.request(http.MethodPost, "/comm/topics/"+topic1.String()+"/merge", tok, map[string]any{"into": topic2}); status != http.StatusNoContent {
		t.Fatalf("merge status %d", status)
	}
	var moved int
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_tags WHERE user_id=$1 AND tag_id=$2 AND kind='topic'`, uid, topic2).Scan(&moved); err != nil || moved != 1 {
		t.Fatalf("merged tags: %d %v", moved, err)
	}
	if status, _ := env.request(http.MethodDelete, "/comm/topics/"+topic2.String(), tok, nil); status != http.StatusNoContent {
		t.Fatalf("delete topic status %d", status)
	}
	if status, _ := env.request(http.MethodDelete, "/comm/topics/"+topic2.String(), tok, nil); status != http.StatusNotFound {
		t.Fatalf("delete missing topic status %d", status)
	}

	// Meetings.
	var meetingID uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `INSERT INTO comm_meetings (user_id, status, title, meeting_at, audio_path, audio_mime, audio_size)
		VALUES ($1,'queued','Weekly sync',now() - interval '1 hour','meetings/1/recording.mp3','audio/mpeg',1024) RETURNING id`, uid).Scan(&meetingID); err != nil {
		t.Fatal(err)
	}
	status, meetings := env.json(http.MethodGet, "/comm/meetings?status=active", tok, nil)
	if status != http.StatusOK || len(meetings["items"].([]any)) != 1 {
		t.Fatalf("meetings list: %d %+v", status, meetings)
	}
	status, meeting := env.json(http.MethodGet, "/comm/meetings/"+meetingID.String(), tok, nil)
	if status != http.StatusOK || meeting["title"] != "Weekly sync" || meeting["status"] != "queued" {
		t.Fatalf("meeting get: %d %+v", status, meeting)
	}
	if status, _ := env.request(http.MethodPost, "/comm/meetings", tok, map[string]any{"title": "x"}); status != http.StatusBadRequest {
		t.Fatalf("meeting upload without multipart status %d", status)
	}
	if status, _ := env.request(http.MethodPost, "/comm/meetings/"+meetingID.String()+"/cancel", tok, nil); status != http.StatusNoContent {
		t.Fatalf("cancel meeting status %d", status)
	}
	if status, _ := env.request(http.MethodPost, "/comm/meetings/"+meetingID.String()+"/retry", tok, nil); status != http.StatusConflict {
		t.Fatalf("retry cancelled status %d", status)
	}
	mustExec(t, env.pool, `UPDATE comm_meetings SET status='failed', error_class='asr' WHERE id=$1`, meetingID)
	status, meeting = env.json(http.MethodPost, "/comm/meetings/"+meetingID.String()+"/retry", tok, nil)
	if status != http.StatusOK || meeting["status"] != "queued" {
		t.Fatalf("retry failed meeting: %d %+v", status, meeting)
	}
	// Confirmed proposals require a note.
	status, out := env.json(http.MethodPost, "/comm/meetings/"+meetingID.String()+"/commitments", tok, map[string]any{
		"items": []map[string]any{{"owe": "mine", "text": "Prepare slides", "due": "2026-12-31"}}})
	if status != http.StatusConflict || out["error"].(map[string]any)["code"] != "meeting_not_ready" {
		t.Fatalf("confirm without note: %d %+v", status, out)
	}
	mustExec(t, env.pool, `UPDATE comm_meetings SET status='ready', note_id=$2 WHERE id=$1`, meetingID, note1)
	status, out = env.json(http.MethodPost, "/comm/meetings/"+meetingID.String()+"/commitments", tok, map[string]any{
		"items": []map[string]any{
			{"owe": "mine", "text": "Prepare slides", "due": "2026-12-31"},
			{"owe": "person", "text": "Review budget", "personName": "Bob"},
		}})
	if status != http.StatusOK {
		t.Fatalf("confirm: %d %+v", status, out)
	}
	var meetingCommitments int
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM commitments WHERE user_id=$1 AND origin='meeting'`, uid).Scan(&meetingCommitments); err != nil || meetingCommitments != 2 {
		t.Fatalf("meeting commitments: %d %v", meetingCommitments, err)
	}
}

func TestLifecycleEventsKeepAndPurgeData(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	other := uuid.New()
	tok := env.token(uid)
	insertNote(t, env.pool, uid, "Keep me", "archived user data")
	insertNote(t, env.pool, other, "Other user", "must stay")
	if status, _ := env.request(http.MethodPost, "/memories", tok, map[string]any{"text": "fact"}); status != http.StatusOK {
		t.Fatalf("seed memory status %d", status)
	}
	event := func(kind string) (int, map[string]any) {
		return env.json(http.MethodPost, "/internal/v1/events", tok, map[string]any{
			"eventId": uuid.NewString(), "type": kind, "userId": uid.String(), "at": time.Now().UTC(),
		})
	}
	if status, out := event("user.archived"); status != http.StatusOK || out["ok"] != true {
		t.Fatalf("archive event: %d %+v", status, out)
	}
	var archived bool
	if err := env.pool.QueryRow(context.Background(), `SELECT archived_at IS NOT NULL FROM plugin_user_state WHERE user_id=$1`, uid).Scan(&archived); err != nil || !archived {
		t.Fatalf("archived state: %v %v", archived, err)
	}
	var notes int
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_notes WHERE user_id=$1`, uid).Scan(&notes); err != nil || notes != 1 {
		t.Fatalf("archive removed notes: %d %v", notes, err)
	}
	if status, _ := event("user.restored"); status != http.StatusOK {
		t.Fatalf("restore event status %d", status)
	}
	if err := env.pool.QueryRow(context.Background(), `SELECT archived_at IS NULL FROM plugin_user_state WHERE user_id=$1`, uid).Scan(&archived); err != nil || !archived {
		t.Fatalf("restored state: %v %v", archived, err)
	}
	if status, _ := event("user.purged"); status != http.StatusOK {
		t.Fatalf("purge event status %d", status)
	}
	for _, q := range []string{
		`SELECT count(*) FROM memories WHERE user_id=$1`,
		`SELECT count(*) FROM comm_notes WHERE user_id=$1`,
		`SELECT count(*) FROM plugin_user_state WHERE user_id=$1`,
	} {
		var n int
		if err := env.pool.QueryRow(context.Background(), q, uid).Scan(&n); err != nil || n != 0 {
			t.Fatalf("purge left rows (%s): %d %v", q, n, err)
		}
	}
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_notes WHERE user_id=$1`, other).Scan(&notes); err != nil || notes != 1 {
		t.Fatalf("purge removed another user's notes: %d %v", notes, err)
	}
}

func TestCollectJobCreatesBatchesFromPluginAdapters(t *testing.T) {
	collect.Register(&fakeSourceAdapter{})
	env := testEnvWith(t, nil)
	uid := uuid.New()
	tok := env.token(uid)
	itemID := uuid.New()
	jobID := uuid.New()
	runID := uuid.New()
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, status, settings, job_id) VALUES ($1,'collect',true,'active',$2,$3)`,
		uid, `{"sources":[{"itemId":"`+itemID.String()+`","source":"fakesrc"}],"interval":"1h"}`, jobID)
	status, out := env.json(http.MethodPost, "/internal/v1/jobs/memory.collect", tok, map[string]any{
		"jobId": jobID, "runId": runID, "kind": "memory.collect", "userId": uid, "payload": map[string]any{"interval": "1h"},
	})
	if status != http.StatusOK || out["result"] != "ok" || out["batches"].(float64) != 1 || out["threads"].(float64) != 1 || out["messages"].(float64) != 0 {
		t.Fatalf("collect job: %d %+v", status, out)
	}
	var runStatus, runSummary string
	if err := env.pool.QueryRow(context.Background(), `SELECT status, COALESCE(summary,'') FROM memory_task_runs WHERE id=$1`, runID).Scan(&runStatus, &runSummary); err != nil || runStatus != "succeeded" || runSummary != "messages:0 notes:0" {
		t.Fatalf("collect task run: status=%q summary=%q err=%v", runStatus, runSummary, err)
	}
	status, tasks := env.json(http.MethodGet, "/memory-tasks", tok, nil)
	if status != http.StatusOK {
		t.Fatalf("tasks status %d", status)
	}
	var collectTask map[string]any
	for _, item := range tasks["items"].([]any) {
		if m := item.(map[string]any); m["kind"] == "collect" {
			collectTask = m
		}
	}
	lastRun, _ := collectTask["lastRun"].(map[string]any)
	if lastRun == nil || lastRun["status"] != "succeeded" || lastRun["summary"] != "messages:0 notes:0" || lastRun["at"] == nil {
		t.Fatalf("collect last run: %+v", collectTask)
	}
	var threadsJSON []byte
	var state string
	if err := env.pool.QueryRow(context.Background(), `SELECT status, threads::text FROM comm_batches WHERE user_id=$1`, uid).Scan(&state, &threadsJSON); err != nil || state != "queued" || !strings.Contains(string(threadsJSON), "t1") {
		t.Fatalf("batch: %s %s %v", state, string(threadsJSON), err)
	}
	var pending string
	if err := env.pool.QueryRow(context.Background(), `SELECT COALESCE(pending_cursor,'') FROM comm_cursors WHERE user_id=$1 AND item_id=$2 AND source='fakesrc'`, uid, itemID).Scan(&pending); err != nil || pending != "cur2" {
		t.Fatalf("pending cursor: %q %v", pending, err)
	}
	if status, _ := env.request(http.MethodPost, "/internal/v1/jobs/memory.collect", tok, map[string]any{"kind": "memory.collect"}); status != http.StatusUnprocessableEntity {
		t.Fatalf("collect without user status %d", status)
	}
	if status, _ := env.request(http.MethodPost, "/internal/v1/jobs/other", tok, map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("unknown job status %d", status)
	}
}

func TestCollectSkipsDisconnectedSource(t *testing.T) {
	collect.Register(&fakeSourceAdapter{})
	disconnected := uuid.New()
	connected := uuid.New()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/plugins/memory/sources" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[` +
			`{"id":"` + disconnected.String() + `","name":"gmail","title":"Gmail","mode":"personal","adapter":"gmail","commSource":true,"published":true,"connected":false},` +
			`{"id":"` + connected.String() + `","name":"mail","title":"Mail","mode":"personal","adapter":"fakesrc","commSource":true,"published":true,"connected":true}` +
			`]}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, status, settings) VALUES ($1,'collect',true,'active',$2)`,
		uid, `{"sources":[{"itemId":"`+disconnected.String()+`","source":"fakesrc"},{"itemId":"`+connected.String()+`","source":"fakesrc"}],"interval":"1h"}`)
	status, out := env.json(http.MethodPost, "/internal/v1/jobs/memory.collect", tok, map[string]any{
		"jobId": uuid.New(), "runId": uuid.New(), "kind": "memory.collect", "userId": uid, "payload": map[string]any{"interval": "1h"},
	})
	if status != http.StatusOK || out["result"] != "ok" || out["batches"].(float64) != 1 {
		t.Fatalf("collect with disconnected source: %d %+v", status, out)
	}
	var n int
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_batches WHERE user_id=$1 AND item_id=$2`, uid, disconnected).Scan(&n); err != nil || n != 0 {
		t.Fatalf("disconnected source batches: %d %v", n, err)
	}
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_batches WHERE user_id=$1 AND item_id=$2`, uid, connected).Scan(&n); err != nil || n != 1 {
		t.Fatalf("connected source batches: %d %v", n, err)
	}
}

func TestPurgeRetentionKeepsArchivedAndOpenCommitments(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	archived := uuid.New()
	tok := env.token(uid)

	oldGone := insertNote(t, env.pool, uid, "Old gone", "expired")
	oldKeep := insertNote(t, env.pool, uid, "Old with open commitment", "keep")
	archivedNote := insertNote(t, env.pool, archived, "Archived old", "keep until account purge")
	mustExec(t, env.pool, `UPDATE comm_notes SET last_at = now() - interval '13 months', first_at = now() - interval '13 months'
		WHERE id = ANY($1)`, []uuid.UUID{oldGone, oldKeep, archivedNote})
	mustExec(t, env.pool, `INSERT INTO commitments (user_id, note_id, text, direction, origin) VALUES ($1,$2,'still open','mine','collected')`, uid, oldKeep)
	mustExec(t, env.pool, `INSERT INTO plugin_user_state (user_id, archived_at) VALUES ($1, now())`, archived)
	mustExec(t, env.pool, `INSERT INTO comm_tombstones (user_id, item_id, source, thread_key, day_key, deleted_at)
		VALUES ($1,$2,'email','t','2025-01-01', now() - interval '13 months')`, uid, uuid.New())
	mustExec(t, env.pool, `INSERT INTO comm_batches (user_id, item_id, source, threads, status, created_at)
		VALUES ($1,$2,'email','[]','done', now() - interval '8 days')`, uid, uuid.New())

	status, out := env.json(http.MethodPost, "/internal/v1/jobs/memory.cleanup", tok, map[string]any{
		"jobId": uuid.New(), "runId": uuid.New(), "kind": "memory.cleanup", "payload": map[string]any{},
	})
	if status != http.StatusOK || out["result"] != "ok" || out["notes"].(float64) != 1 {
		t.Fatalf("cleanup job: %d %+v", status, out)
	}
	var gone, kept, keptArchived, tombstones, batches int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_notes WHERE id=$1`, oldGone).Scan(&gone)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_notes WHERE id=$1`, oldKeep).Scan(&kept)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_notes WHERE id=$1`, archivedNote).Scan(&keptArchived)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_tombstones WHERE user_id=$1`, uid).Scan(&tombstones)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_batches WHERE user_id=$1`, uid).Scan(&batches)
	if gone != 0 || kept != 1 || keptArchived != 1 || tombstones != 0 || batches != 0 {
		t.Fatalf("purge result: gone=%d kept=%d archived=%d tombstones=%d batches=%d", gone, kept, keptArchived, tombstones, batches)
	}
}

// FTR.NAB.MEM-0004, issue #35: the hourly memory.levels job snapshots note
// levels and commitment counters into comm_level_days for the current UTC day
// and replaces an earlier snapshot of the same day.
func TestLevelsSnapshotWritesAndReplacesDay(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	tok := env.token(uid)
	noteDay := insertNote(t, env.pool, uid, "Day note", "day summary")
	noteWeek := insertNote(t, env.pool, uid, "Week note", "week summary")
	mustExec(t, env.pool, `UPDATE comm_notes SET level='week' WHERE id=$1`, noteWeek)

	now := time.Now().UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dayStr := day.Format(dateOnly)
	// A stale snapshot of the same day has to be replaced.
	mustExec(t, env.pool, `INSERT INTO comm_level_days (user_id, day, level, records) VALUES ($1,$2,'month',999)`, uid, dayStr)
	mustExec(t, env.pool, `INSERT INTO commitments (user_id, note_id, text, direction, origin, state, due)
		VALUES ($1,$2,'open','mine','collected','open',$3::date),
		       ($1,$2,'overdue','mine','collected','open',$4::date)`,
		uid, noteDay, day.AddDate(0, 0, 1).Format(dateOnly), day.AddDate(0, 0, -1).Format(dateOnly))
	mustExec(t, env.pool, `INSERT INTO commitments (user_id, note_id, text, direction, origin, state, closed_at)
		VALUES ($1,$2,'closed today','mine','collected','done',$3),
		       ($1,$2,'closed yesterday','mine','collected','done',$4)`,
		uid, noteDay, day.Add(12*time.Hour), day.AddDate(0, 0, -1).Add(12*time.Hour))

	run := func() {
		t.Helper()
		status, out := env.json(http.MethodPost, "/internal/v1/jobs/memory.levels", tok, map[string]any{
			"jobId": uuid.New(), "runId": uuid.New(), "kind": "memory.levels", "payload": map[string]any{},
		})
		if status != http.StatusOK || out["result"] != "ok" {
			t.Fatalf("levels job: %d %+v", status, out)
		}
	}
	levels := func() map[string]int {
		t.Helper()
		rows, err := env.pool.Query(context.Background(), `SELECT level, records FROM comm_level_days WHERE user_id=$1 AND day=$2`, uid, dayStr)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]int{}
		for rows.Next() {
			var level string
			var records int
			if err := rows.Scan(&level, &records); err != nil {
				t.Fatal(err)
			}
			out[level] = records
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	run()
	got := levels()
	if got["day"] != 1 || got["week"] != 1 || got["commitments_open"] != 2 || got["commitments_overdue"] != 1 ||
		got["commitments_closed"] != 1 || got["month"] != 0 {
		t.Fatalf("levels after snapshot: %+v", got)
	}

	// A later snapshot of the same day replaces the row values instead of adding a second set.
	insertNote(t, env.pool, uid, "Another day note", "summary")
	run()
	got = levels()
	if got["day"] != 2 || got["week"] != 1 || got["commitments_open"] != 2 || got["commitments_overdue"] != 1 || got["commitments_closed"] != 1 {
		t.Fatalf("levels after second snapshot: %+v", got)
	}
	var rows int
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_level_days WHERE user_id=$1 AND day=$2`, uid, dayStr).Scan(&rows); err != nil || rows != 5 {
		t.Fatalf("level rows for day: %d %v", rows, err)
	}
}

func TestReconcileSystemJobs(t *testing.T) {
	var mu sync.Mutex
	var created []map[string]any
	var getCalls int
	ids := map[string]string{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/internal/v1/plugins/memory/jobs" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			id := uuid.NewString()
			ids[body["kind"].(string)] = id
			created = append(created, body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"` + id + `"}`))
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/internal/v1/plugins/memory/jobs/") {
			getCalls++
			id := strings.TrimPrefix(r.URL.Path, "/internal/v1/plugins/memory/jobs/")
			found := false
			for _, v := range ids {
				if v == id {
					found = true
				}
			}
			if !found {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":"plugin_job_unknown","message":"job not found"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"` + id + `","state":"active"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	server := NewServer(env.cfg, env.pool)
	server.reconcileSystemJobs(context.Background())
	if len(created) != 5 {
		t.Fatalf("created system jobs: %+v", created)
	}
	kinds := map[string]string{}
	for _, c := range created {
		kinds[c["kind"].(string)] = c["schedule"].(string)
	}
	if kinds["memory.compact"] == "" || kinds["memory.embed"] == "" || kinds["memory.cleanup"] == "" || kinds["memory.levels"] != "0 * * * *" || kinds["memory.review"] != "* * * * *" {
		t.Fatalf("system job kinds: %+v", kinds)
	}
	server.reconcileSystemJobs(context.Background())
	if len(created) != 5 || getCalls != 5 {
		t.Fatalf("second reconcile created=%d getCalls=%d", len(created), getCalls)
	}
	var raw string
	if err := env.pool.QueryRow(context.Background(), `SELECT value::text FROM plugin_settings WHERE key=$1`, systemJobsKey).Scan(&raw); err != nil || !strings.Contains(raw, "memory.compact") {
		t.Fatalf("system job ids: %q %v", raw, err)
	}
}

func TestMemoryTaskLastRunFailure(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	tok := env.token(uid)
	jobID := uuid.New()
	runID := uuid.New()
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, status, settings, job_id) VALUES ($1,'digest_day',true,'active',$2,$3)`,
		uid, `{"time":"09:00","days":[1,2,3,4,5],"channel":"web"}`, jobID)
	if status, _ := env.request(http.MethodPost, "/internal/v1/jobs/memory.digest", tok, map[string]any{
		"jobId": jobID, "runId": runID, "kind": "memory.digest", "userId": uid, "payload": map[string]any{"kind": "digest_day"},
	}); status != http.StatusServiceUnavailable {
		t.Fatalf("digest without core status %d", status)
	}
	var runStatus, errText string
	if err := env.pool.QueryRow(context.Background(), `SELECT status, COALESCE(error_text,'') FROM memory_task_runs WHERE id=$1`, runID).Scan(&runStatus, &errText); err != nil || runStatus != "failed" || !strings.Contains(errText, "core message delivery") {
		t.Fatalf("failed task run: status=%q error=%q err=%v", runStatus, errText, err)
	}
	status, tasks := env.json(http.MethodGet, "/memory-tasks", tok, nil)
	if status != http.StatusOK {
		t.Fatalf("tasks status %d", status)
	}
	var dayTask map[string]any
	for _, item := range tasks["items"].([]any) {
		if m := item.(map[string]any); m["kind"] == "digest_day" {
			dayTask = m
		}
	}
	lastRun, _ := dayTask["lastRun"].(map[string]any)
	if lastRun == nil || lastRun["status"] != "failed" || lastRun["error"] == nil || lastRun["at"] == nil {
		t.Fatalf("failed last run: %+v", dayTask)
	}
}

type fakeSourceAdapter struct{}

func (f *fakeSourceAdapter) Kind() string { return "fake" }
func (f *fakeSourceAdapter) Sources() []collect.Source {
	return []collect.Source{{Key: "fakesrc", Title: "Fake"}}
}
func (f *fakeSourceAdapter) ReadTools() []string                        { return []string{"read"} }
func (f *fakeSourceAdapter) Link(string, collect.Thread, string) string { return "" }
func (f *fakeSourceAdapter) TimePrecision(string) string                { return "day" }
func (f *fakeSourceAdapter) CheckTools([]string) error                  { return nil }
func (f *fakeSourceAdapter) ReadCall(string, collect.Thread) collect.ToolCall {
	return collect.ToolCall{Tool: "read", Args: map[string]any{}}
}
func (f *fakeSourceAdapter) ThreadOf(string, json.RawMessage) (string, bool) { return "t1", true }
func (f *fakeSourceAdapter) ReadIdentifiers(string, json.RawMessage, json.RawMessage) []collect.Identifier {
	return nil
}
func (f *fakeSourceAdapter) Changes(context.Context, collect.Caller, string, string, time.Time, time.Time, collect.Exclusions) (collect.ChangeSet, error) {
	return collect.ChangeSet{Cursor: "cur2", Threads: []collect.Thread{{Key: "t1", DayKey: "2026-12-19", Participants: []string{"alice@example.com"}, Messages: []collect.Msg{{ID: "m1"}}}}}, nil
}

var _ = os.Getenv
var _ = pgxpool.Pool{}

func TestAdminUsageAndSources(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	tok := env.token(uid)
	mustExec(t, env.pool, `INSERT INTO comm_settings (user_id, consent_at, notes_count) VALUES ($1, now(), 5)`, uid)
	mustExec(t, env.pool, `INSERT INTO comm_usage (user_id, month, runs, cost_usd, compact_cost_usd) VALUES ($1, '2026-12-01', 2, 1.5, 0.5)`, uid)
	mustExec(t, env.pool, `INSERT INTO comm_usage_days (user_id, day, runs, created, cost_collect, cost_compact) VALUES ($1, '2026-12-01', 2, 3, 1.0, 0.5)`, uid)
	mustExec(t, env.pool, `INSERT INTO comm_usage_source_days (user_id, day, item_id, source, messages) VALUES ($1, '2026-12-01', $2, 'email', 4)`, uid, uuid.New())
	mustExec(t, env.pool, `INSERT INTO comm_level_days (user_id, day, level, records) VALUES ($1, '2026-12-01', 'day', 2)`, uid)
	mustExec(t, env.pool, `INSERT INTO comm_meetings (user_id, status, title, meeting_at, duration_seconds, audio_path, audio_mime, audio_size, cost_usd)
		VALUES ($1, 'ready', 'Sync', '2026-12-05T10:00:00Z', 600, 'meetings/x/recording.mp3', 'audio/mpeg', 10, 0.2)`, uid)

	status, out := env.json(http.MethodGet, "/comm/usage?month=2026-12", tok, nil)
	if status != http.StatusOK {
		t.Fatalf("usage status %d: %+v", status, out)
	}
	if out["notes"].(float64) != 5 || out["costUsd"].(float64) != 1.5 || out["activeUsers"].(float64) != 1 {
		t.Fatalf("usage totals: %+v", out)
	}
	cost := out["cost"].(map[string]any)
	if cost["compact"].(float64) != 0.5 || cost["collect"].(float64) != 1.0 || cost["meetings"].(float64) != 0.2 {
		t.Fatalf("usage cost split: %+v", cost)
	}
	meetings := out["meetings"].(map[string]any)
	if meetings["count"].(float64) != 1 || meetings["minutes"].(float64) != 10 {
		t.Fatalf("usage meetings: %+v", meetings)
	}
	if levels := out["levels"].(map[string]any); levels["day"].(float64) != 2 {
		t.Fatalf("usage levels: %+v", levels)
	}
	items := out["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["notes"].(float64) != 5 {
		t.Fatalf("usage items: %+v", items)
	}

	status, daily := env.json(http.MethodGet, "/comm/usage/daily?month=2026-12", tok, nil)
	if status != http.StatusOK {
		t.Fatalf("daily status %d: %+v", status, daily)
	}
	days := daily["days"].([]any)
	if len(days) != 31 {
		t.Fatalf("daily days: %d", len(days))
	}
	d1 := days[0].(map[string]any)
	if d1["day"] != "2026-12-01" || d1["costCollect"].(float64) != 1.0 || d1["created"].(float64) != 3 || d1["messages"].(float64) != 4 {
		t.Fatalf("daily first day: %+v", d1)
	}
	if d1["levels"].(map[string]any)["day"].(float64) != 2 {
		t.Fatalf("daily levels: %+v", d1)
	}

	status, src := env.json(http.MethodGet, "/comm/sources", tok, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("sources without core: %d %+v", status, src)
	}
}

func TestAdminUsageIncludesEmailsLevelsAndLastRun(t *testing.T) {
	uid := uuid.New()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/plugins/memory/users/emails" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"emails":{"` + uid.String() + `":"makarkhin@gmail.com"}}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	tok := env.token(uid)
	mustExec(t, env.pool, `INSERT INTO comm_settings (user_id, consent_at, notes_count) VALUES ($1, now(), 5)`, uid)
	mustExec(t, env.pool, `INSERT INTO comm_usage (user_id, month, runs, cost_usd, compact_cost_usd) VALUES ($1, '2026-12-01', 2, 1.5, 0.5)`, uid)
	mustExec(t, env.pool, `INSERT INTO comm_level_days (user_id, day, level, records) VALUES ($1, '2026-12-01', 'day', 2), ($1, '2026-12-01', 'commitments_open', 3)`, uid)
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, status) VALUES ($1, 'collect', true, 'active')`, uid)
	mustExec(t, env.pool, `INSERT INTO memory_task_runs (id, task_id, user_id, status, summary, started_at) VALUES ($1, $2, $3, 'succeeded', 'paused:source_access', '2026-12-02T10:00:00Z')`,
		uuid.New(), uuid.New(), uid)
	status, out := env.json(http.MethodGet, "/comm/usage?month=2026-12", tok, nil)
	if status != http.StatusOK {
		t.Fatalf("usage status %d: %+v", status, out)
	}
	if enabled := out["enabledUsers"].(float64); enabled != 1 {
		t.Fatalf("enabled users: %+v", out["enabledUsers"])
	}
	outcomes := out["collect"].(map[string]any)["outcomes"].(map[string]any)
	if outcomes["source_access"].(float64) != 1 {
		t.Fatalf("outcomes: %+v", outcomes)
	}
	items := out["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items: %+v", items)
	}
	row := items[0].(map[string]any)
	if row["email"] != "makarkhin@gmail.com" {
		t.Fatalf("email: %+v", row["email"])
	}
	if row["levels"].(map[string]any)["day"].(float64) != 2 || row["openCommitments"].(float64) != 3 {
		t.Fatalf("row levels: %+v", row)
	}
	last, ok := row["lastCollect"].(map[string]any)
	if !ok || last["outcome"] != "source_access" {
		t.Fatalf("last collect: %+v", row["lastCollect"])
	}
}

func TestSourcesProxyCoreCatalog(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	var gotBody map[string]any
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		if r.Method == http.MethodPatch {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":"11111111-1111-1111-1111-111111111111","name":"gmail","adapter":"gmail","commSource":true}],"adapters":["gmail","mail","vkworkspace"]}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	tok := env.token(uuid.New())
	status, out := env.json(http.MethodGet, "/comm/sources", tok, nil)
	if status != http.StatusOK || len(out["items"].([]any)) != 1 {
		t.Fatalf("sources proxy: %d %+v", status, out)
	}
	adapters := out["adapters"].([]any)
	for _, want := range []string{"gmail", "mail", "vkworkspace"} {
		found := false
		for _, a := range adapters {
			found = found || a == want
		}
		if !found {
			t.Fatalf("sources adapters missing %s: %+v", want, adapters)
		}
	}
	if gotMethod != http.MethodGet || gotPath != "/internal/v1/plugins/memory/sources" || gotAuth != "Bearer secret" {
		t.Fatalf("core sources call: %s %s %s", gotMethod, gotPath, gotAuth)
	}
	item := uuid.New()
	if status, _ := env.request(http.MethodPatch, "/comm/sources/"+item.String(), tok, map[string]any{"adapter": "gmail", "commSource": true}); status != http.StatusNoContent {
		t.Fatalf("source patch status %d", status)
	}
	if gotMethod != http.MethodPatch || gotPath != "/internal/v1/plugins/memory/sources/"+item.String() || gotAuth != "Bearer secret" || gotBody["adapter"] != "gmail" || gotBody["commSource"] != true {
		t.Fatalf("core source patch: %s %s auth=%s body=%+v", gotMethod, gotPath, gotAuth, gotBody)
	}
}

func TestEmbedJobUsesCoreModelGateway(t *testing.T) {
	var calls int
	var gotPath, gotAuth string
	var gotBody map[string]any
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"embeddings":[[0.1,0.2,0.3]],"model":"emb-v1","usage":{"promptTokens":5},"costUsd":0.0001}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)
	job := func() (int, map[string]any) {
		return env.json(http.MethodPost, "/internal/v1/jobs/memory.embed", tok, map[string]any{
			"jobId": uuid.New(), "runId": uuid.New(), "kind": "memory.embed", "payload": map[string]any{"limit": 10},
		})
	}
	// No embeddings model configured: the job succeeds without calling the gateway.
	status, out := job()
	if status != http.StatusOK || out["skipped"] != "embeddings_not_configured" || calls != 0 {
		t.Fatalf("unconfigured embed job: %d %+v calls=%d", status, out, calls)
	}
	status, _ = env.json(http.MethodPatch, "/settings/comm", tok, map[string]any{
		"embeddings": map[string]any{"connectionId": "conn-1", "model": "emb-v1"}, "thinkingOff": true,
	})
	if status != http.StatusOK {
		t.Fatalf("settings status %d", status)
	}
	noteID := insertNote(t, env.pool, uid, "Project alpha", "alpha summary")
	status, out = job()
	if status != http.StatusOK || out["result"] != "ok" || out["embedded"].(float64) != 1 || out["model"] != "emb-v1" {
		t.Fatalf("embed job: %d %+v", status, out)
	}
	if calls != 1 || gotPath != "/internal/v1/plugins/memory/models/embeddings" || gotAuth != "Bearer secret" {
		t.Fatalf("core call: calls=%d path=%q auth=%q", calls, gotPath, gotAuth)
	}
	if gotBody["connectionId"] != "conn-1" || gotBody["model"] != "emb-v1" || gotBody["thinkingOff"] != true {
		t.Fatalf("core body: %+v", gotBody)
	}
	input := gotBody["input"].([]any)
	if len(input) != 1 || !strings.Contains(input[0].(string), "Project alpha") {
		t.Fatalf("embedding input: %+v", input)
	}
	var model string
	var dims int
	if err := env.pool.QueryRow(context.Background(), `SELECT model, vector_dims(embedding) FROM comm_note_vectors WHERE user_id=$1 AND note_id=$2`, uid, noteID).Scan(&model, &dims); err != nil {
		t.Fatalf("stored vector: %v", err)
	}
	if model != "emb-v1" || dims != 3 {
		t.Fatalf("stored vector: model=%q dims=%d", model, dims)
	}
	// The vector is current: the next run does not call the model again.
	status, out = job()
	if status != http.StatusOK || out["embedded"].(float64) != 0 || calls != 1 {
		t.Fatalf("second embed job: %d %+v calls=%d", status, out, calls)
	}
}

func TestMCPCommToolsAndConsent(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	other := uuid.New()
	tok := env.token(uid)
	otherTok := env.token(other)

	mcpCall := func(token, name string, args map[string]any) (string, bool) {
		t.Helper()
		status, out := env.json(http.MethodPost, "/mcp", token, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		if status != http.StatusOK {
			t.Fatalf("mcp %s status %d", name, status)
		}
		res := out["result"].(map[string]any)
		content := res["content"].([]any)[0].(map[string]any)
		return content["text"].(string), res["isError"].(bool)
	}
	toolsList := func(token string) []any {
		t.Helper()
		status, out := env.json(http.MethodPost, "/mcp", token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}})
		if status != http.StatusOK {
			t.Fatalf("tools/list status %d", status)
		}
		return out["result"].(map[string]any)["tools"].([]any)
	}

	if n := len(toolsList(tok)); n != 3 {
		t.Fatalf("without consent only memory tools are offered: %d", n)
	}
	if _, isErr := mcpCall(tok, "comm_search", map[string]any{"query": "x"}); !isErr {
		t.Fatal("comm_search without consent must fail")
	}
	if status, _ := env.request(http.MethodPut, "/comm/consent", tok, map[string]any{"accepted": true}); status != http.StatusNoContent {
		t.Fatalf("consent status %d", status)
	}
	if n := len(toolsList(tok)); n != 7 {
		t.Fatalf("with consent 7 tools are offered: %d", n)
	}
	if n := len(toolsList(otherTok)); n != 3 {
		t.Fatalf("other user has no consent: %d", n)
	}

	// Person, topic and a note.
	status, person := env.json(http.MethodPost, "/comm/people", tok, map[string]any{"name": "Alice", "email": "alice@example.com"})
	if status != http.StatusCreated {
		t.Fatalf("person status %d", status)
	}
	personID, _ := uuid.Parse(person["id"].(string))
	noteID := insertNote(t, env.pool, uid, "Project alpha", "agreed to send the report")
	var topicID uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `INSERT INTO comm_topics (user_id, name, name_key) VALUES ($1,'Alpha','alpha') RETURNING id`, uid).Scan(&topicID); err != nil {
		t.Fatal(err)
	}
	mustExec(t, env.pool, `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id) VALUES ($1,$2,'person',$3)`, uid, noteID, personID)
	mustExec(t, env.pool, `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id) VALUES ($1,$2,'topic',$3)`, uid, noteID, topicID)

	text, isErr := mcpCall(tok, "comm_search", map[string]any{"query": "alpha", "person": "Alice", "topic": "Alpha"})
	if isErr || !strings.Contains(text, "Project alpha") || !strings.Contains(text, "Alice") || !strings.Contains(text, "agreed to send the report") {
		t.Fatalf("comm_search: isErr=%v %q", isErr, text)
	}
	if text, isErr = mcpCall(tok, "comm_search", map[string]any{"person": "Nobody"}); !isErr || !strings.Contains(text, "no person") {
		t.Fatalf("comm_search unknown person: isErr=%v %q", isErr, text)
	}

	text, isErr = mcpCall(tok, "commitment_create", map[string]any{"text": "Send the report", "direction": "mine", "person": "Alice", "due": "2026-12-31"})
	if isErr || !strings.Contains(text, "Saved [") {
		t.Fatalf("commitment_create: isErr=%v %q", isErr, text)
	}
	var cid uuid.UUID
	var direction, origin, personName string
	var due string
	if err := env.pool.QueryRow(context.Background(), `SELECT c.id, c.direction, c.origin, c.due::text, COALESCE(p.name,'')
		FROM commitments c LEFT JOIN comm_people p ON p.id=c.person_id WHERE c.user_id=$1 AND c.text='Send the report'`, uid).
		Scan(&cid, &direction, &origin, &due, &personName); err != nil {
		t.Fatalf("created commitment: %v", err)
	}
	if direction != "mine" || origin != "chat" || due != "2026-12-31" || personName != "Alice" {
		t.Fatalf("created commitment: %s %s %s %s", direction, origin, due, personName)
	}
	// A person known only by a name is created without an email.
	if text, isErr = mcpCall(tok, "commitment_create", map[string]any{"text": "Review budget", "direction": "theirs", "person": "Bob"}); isErr {
		t.Fatalf("commitment_create named person: %q", text)
	}
	var bobCount int
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_people WHERE user_id=$1 AND name='Bob' AND email IS NULL`, uid).Scan(&bobCount); err != nil || bobCount != 1 {
		t.Fatalf("Bob person: %d %v", bobCount, err)
	}

	text, isErr = mcpCall(tok, "commitment_list", map[string]any{"state": "open"})
	if isErr || !strings.Contains(text, "Send the report") || !strings.Contains(text, "Review budget") || !strings.Contains(text, "Alice") {
		t.Fatalf("commitment_list: isErr=%v %q", isErr, text)
	}
	text, isErr = mcpCall(tok, "commitment_update", map[string]any{"id": cid.String(), "state": "done"})
	if isErr || !strings.Contains(text, "Updated") {
		t.Fatalf("commitment_update: isErr=%v %q", isErr, text)
	}
	var state string
	var closedBy *string
	if err := env.pool.QueryRow(context.Background(), `SELECT state, closed_by FROM commitments WHERE id=$1`, cid).Scan(&state, &closedBy); err != nil || state != "done" || closedBy == nil || *closedBy != "agent" {
		t.Fatalf("closed commitment: %s %v %v", state, closedBy, err)
	}
	text, isErr = mcpCall(tok, "commitment_list", map[string]any{"state": "closed"})
	if isErr || !strings.Contains(text, "Send the report") || !strings.Contains(text, "by agent") {
		t.Fatalf("closed commitment_list: isErr=%v %q", isErr, text)
	}
	text, isErr = mcpCall(tok, "commitment_update", map[string]any{"id": cid.String(), "due": ""})
	if isErr || !strings.Contains(text, "no due day") {
		t.Fatalf("clear due: isErr=%v %q", isErr, text)
	}
}

func TestMCPCollectorTools(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	tok := env.token(uid)
	svcTok := env.tokenScope(uid, "service")

	mcpCall := func(token, name string, args map[string]any) (string, bool) {
		t.Helper()
		status, out := env.json(http.MethodPost, "/mcp", token, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		if status != http.StatusOK {
			t.Fatalf("mcp %s status %d", name, status)
		}
		res := out["result"].(map[string]any)
		content := res["content"].([]any)[0].(map[string]any)
		return content["text"].(string), res["isError"].(bool)
	}
	mcpTools := func(token string) []any {
		t.Helper()
		status, out := env.json(http.MethodPost, "/mcp", token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}})
		if status != http.StatusOK {
			t.Fatalf("tools/list status %d", status)
		}
		return out["result"].(map[string]any)["tools"].([]any)
	}
	if status, _ := env.request(http.MethodPut, "/comm/consent", tok, map[string]any{"accepted": true}); status != http.StatusNoContent {
		t.Fatalf("consent status %d", status)
	}
	// User scope sees 7 tools; collector service scope sees 11 (including collector tools).
	if n := len(mcpTools(tok)); n != 7 {
		t.Fatalf("user tools count: %d", n)
	}
	// FTR.NAB.MEM-0005 R8: commitment tools are hidden from the collector until the user enables the switch.
	if n := len(mcpTools(svcTok)); n != 9 {
		t.Fatalf("service tools count without commitments: %d", n)
	}
	if status, _ := env.request(http.MethodPatch, "/memory-tasks/collect", tok, map[string]any{"settings": map[string]any{"collectCommitments": true}}); status != http.StatusOK {
		t.Fatalf("enable collectCommitments: %d", status)
	}
	if n := len(mcpTools(svcTok)); n != 11 {
		t.Fatalf("service tools count: %d", n)
	}

	// Topic matching.
	var topicID uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `INSERT INTO comm_topics (user_id, name, name_key) VALUES ($1,'ИТ стратегия 2027','ит стратегия 2027') RETURNING id`, uid).Scan(&topicID); err != nil {
		t.Fatal(err)
	}
	text, isErr := mcpCall(svcTok, "comm_topic_find", map[string]any{"names": []string{"ит-стратегия", "Проект Альфа"}})
	if isErr || !strings.Contains(text, "ИТ стратегия 2027") || !strings.Contains(text, `"suggestion":"ИТ стратегия 2027"`) {
		t.Fatalf("comm_topic_find: isErr=%v %q", isErr, text)
	}

	// Note save creates the note, people and topics.
	text, isErr = mcpCall(svcTok, "comm_note_save", map[string]any{
		"threadKey": "thread-new", "dayKey": "2026-12-19", "title": "Project alpha", "summary": "Agreed to send the report",
		"people": []map[string]any{{"email": "alice@example.com", "name": "Alice"}}, "topics": []string{"Alpha"},
	})
	if isErr || !strings.Contains(text, "Saved the note of thread-new") {
		t.Fatalf("comm_note_save: isErr=%v %q", isErr, text)
	}
	var noteID uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `SELECT id FROM comm_notes WHERE user_id=$1 AND thread_key='thread-new'`, uid).Scan(&noteID); err != nil {
		t.Fatalf("saved note: %v", err)
	}
	var people, topics int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_tags WHERE user_id=$1 AND note_id=$2 AND kind='person'`, uid, noteID).Scan(&people)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_tags WHERE user_id=$1 AND note_id=$2 AND kind='topic'`, uid, noteID).Scan(&topics)
	if people != 1 || topics != 1 {
		t.Fatalf("note tags: people=%d topics=%d", people, topics)
	}

	// Commitment save from a note and close by collector.
	text, isErr = mcpCall(svcTok, "commitment_save", map[string]any{
		"threadKey": "thread-new", "dayKey": "2026-12-19", "text": "Send the report", "direction": "mine",
		"personEmail": "alice@example.com", "due": "2026-12-31", "basisMessageId": "m-1",
	})
	if isErr || !strings.Contains(text, "Saved the commitment") {
		t.Fatalf("commitment_save: isErr=%v %q", isErr, text)
	}
	var cid uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `SELECT id FROM commitments WHERE user_id=$1 AND note_id=$2 AND text='Send the report'`, uid, noteID).Scan(&cid); err != nil {
		t.Fatalf("saved commitment: %v", err)
	}
	text, isErr = mcpCall(svcTok, "commitment_close", map[string]any{"commitmentId": cid.String(), "basisMessageId": "m-2"})
	if isErr || !strings.Contains(text, "Closed: Send the report") {
		t.Fatalf("commitment_close: isErr=%v %q", isErr, text)
	}
	var state, closedBy, closeBasis string
	if err := env.pool.QueryRow(context.Background(), `SELECT state, COALESCE(closed_by,''), COALESCE(close_basis_message_id,'') FROM commitments WHERE id=$1`, cid).Scan(&state, &closedBy, &closeBasis); err != nil {
		t.Fatal(err)
	}
	if state != "done" || closedBy != "collector" || closeBasis != "m-2" {
		t.Fatalf("closed commitment: %s %s %s", state, closedBy, closeBasis)
	}
	// Linking a chat commitment (`sameAs`) to the thread.
	text, isErr = mcpCall(tok, "commitment_create", map[string]any{"text": "Chat promise", "direction": "theirs"})
	if isErr || !strings.Contains(text, "Saved [") {
		t.Fatalf("commitment_create: %q", text)
	}
	var chatID uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `SELECT id FROM commitments WHERE user_id=$1 AND text='Chat promise'`, uid).Scan(&chatID); err != nil {
		t.Fatal(err)
	}
	text, isErr = mcpCall(svcTok, "commitment_save", map[string]any{
		"threadKey": "thread-new", "dayKey": "2026-12-19", "text": "Chat promise", "direction": "theirs",
		"basisMessageId": "m-3", "sameAs": chatID.String(),
	})
	if isErr || !strings.Contains(text, "Linked the commitment") {
		t.Fatalf("commitment_save sameAs: isErr=%v %q", isErr, text)
	}
	var linkedNote *uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `SELECT note_id FROM commitments WHERE id=$1`, chatID).Scan(&linkedNote); err != nil || linkedNote == nil || *linkedNote != noteID {
		t.Fatalf("linked commitment note: %v %v", linkedNote, err)
	}
}

func TestMemoryTaskSyncsCorePluginJobs(t *testing.T) {
	type call struct {
		method, path, auth string
		body               map[string]any
	}
	var calls []call
	jobID := uuid.New()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, call{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization"), body: body})
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"` + jobID.String() + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)

	// Switching the collection task on creates memory.collect in the core.
	status, task := env.json(http.MethodPatch, "/memory-tasks/collect", tok, map[string]any{
		"enabled": true, "settings": map[string]any{"interval": "4h"},
	})
	if status != http.StatusOK || task["status"] != "active" {
		t.Fatalf("enable collect: %d %+v", status, task)
	}
	if len(calls) != 1 || calls[0].method != http.MethodPost || calls[0].path != "/internal/v1/plugins/memory/jobs" || calls[0].auth != "Bearer secret" {
		t.Fatalf("create call: %+v", calls)
	}
	if calls[0].body["kind"] != "memory.collect" || calls[0].body["schedule"] != "0 */4 * * *" || calls[0].body["userId"] != uid.String() {
		t.Fatalf("create body: %+v", calls[0].body)
	}
	var storedJob *uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `SELECT job_id FROM memory_tasks WHERE user_id=$1 AND kind='collect'`, uid).Scan(&storedJob); err != nil || storedJob == nil || *storedJob != jobID {
		t.Fatalf("stored job id: %v %v", storedJob, err)
	}

	// Switching it off pauses the same job and keeps its id.
	status, _ = env.json(http.MethodPatch, "/memory-tasks/collect", tok, map[string]any{"enabled": false})
	if status != http.StatusOK {
		t.Fatalf("disable collect status %d", status)
	}
	if len(calls) != 2 || calls[1].method != http.MethodPatch || calls[1].path != "/internal/v1/plugins/memory/jobs/"+jobID.String() || calls[1].body["state"] != "paused" {
		t.Fatalf("pause call: %+v", calls[1])
	}
	if err := env.pool.QueryRow(context.Background(), `SELECT job_id FROM memory_tasks WHERE user_id=$1 AND kind='collect'`, uid).Scan(&storedJob); err != nil || storedJob == nil || *storedJob != jobID {
		t.Fatalf("job id after pause: %v %v", storedJob, err)
	}

	// Switching it on again updates the schedule of the same job.
	status, _ = env.json(http.MethodPatch, "/memory-tasks/collect", tok, map[string]any{
		"enabled": true, "settings": map[string]any{"interval": "15m"},
	})
	if status != http.StatusOK {
		t.Fatalf("re-enable collect status %d", status)
	}
	if len(calls) != 3 || calls[2].method != http.MethodPatch || calls[2].body["state"] != "active" || calls[2].body["schedule"] != "*/15 * * * *" {
		t.Fatalf("update call: %+v", calls[2])
	}

	// Daily digest maps to memory.digest with the chosen time and days.
	status, _ = env.json(http.MethodPatch, "/memory-tasks/digest_day", tok, map[string]any{
		"enabled": true, "settings": map[string]any{"time": "08:30", "days": []int{1, 3, 5}},
	})
	if status != http.StatusOK {
		t.Fatalf("enable digest_day status %d", status)
	}
	last := calls[len(calls)-1]
	if last.method != http.MethodPost || last.body["kind"] != "memory.digest" || last.body["schedule"] != "30 8 * * 1,3,5" {
		t.Fatalf("digest call: %+v", last)
	}
	// Weekly digest uses the weekday.
	status, _ = env.json(http.MethodPatch, "/memory-tasks/digest_week", tok, map[string]any{
		"enabled": true, "settings": map[string]any{"time": "10:15", "weekday": 1},
	})
	if status != http.StatusOK {
		t.Fatalf("enable digest_week status %d", status)
	}
	last = calls[len(calls)-1]
	if last.method != http.MethodPost || last.body["kind"] != "memory.digest" || last.body["schedule"] != "15 10 * * 1" {
		t.Fatalf("weekly call: %+v", last)
	}
}

func TestSemanticSearchUsesCoreEmbeddings(t *testing.T) {
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "emb-v1" || body["thinkingOff"] != false {
			t.Errorf("embedding request: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"embeddings":[[1,0]],"model":"emb-v1"}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)
	if status, _ := env.request(http.MethodPatch, "/settings/comm", tok, map[string]any{
		"embeddings": map[string]any{"connectionId": "conn-1", "model": "emb-v1"},
	}); status != http.StatusOK {
		t.Fatalf("settings status %d", status)
	}
	_ = insertNote(t, env.pool, uid, "Alpha day", "alpha text")
	beta := insertNote(t, env.pool, uid, "Beta day", "beta text")
	var alphaID uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `SELECT id FROM comm_notes WHERE user_id=$1 AND title='Alpha day'`, uid).Scan(&alphaID); err != nil {
		t.Fatal(err)
	}
	mustExec(t, env.pool, `INSERT INTO comm_note_vectors (user_id, note_id, model, embedding) VALUES ($1,$2,'emb-v1',$3::halfvec)`, uid, alphaID, "[0,1]")
	mustExec(t, env.pool, `INSERT INTO comm_note_vectors (user_id, note_id, model, embedding) VALUES ($1,$2,'emb-v1',$3::halfvec)`, uid, beta, "[1,0]")

	status, out := env.json(http.MethodGet, "/comm/notes?q=semantic%20query", tok, nil)
	if status != http.StatusOK {
		t.Fatalf("notes status %d", status)
	}
	items := out["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("semantic notes count: %d %+v", len(items), out)
	}
	if items[0].(map[string]any)["id"] != beta.String() {
		t.Fatalf("semantic ranking: first=%v want %s", items[0].(map[string]any)["id"], beta)
	}
	// Without a word match semantic search still returns the closest embedded notes.
	if status, _ := env.request(http.MethodGet, "/comm/notes?q=zzz-no-such-word", tok, nil); status != http.StatusOK {
		t.Fatalf("empty semantic query status %d", status)
	}
	// The MCP comm_search uses the same semantic ranking.
	if status, _ := env.request(http.MethodPut, "/comm/consent", tok, map[string]any{"accepted": true}); status != http.StatusNoContent {
		t.Fatalf("consent status %d", status)
	}
	status, out = env.json(http.MethodPost, "/mcp", tok, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "comm_search", "arguments": map[string]any{"query": "semantic query"}},
	})
	if status != http.StatusOK {
		t.Fatalf("mcp comm_search status %d", status)
	}
	text := out["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Index(text, "## Beta day") < 0 || strings.Index(text, "## Beta day") > strings.Index(text, "## Alpha day") {
		t.Fatalf("mcp semantic ranking: %q", text)
	}
}

func TestDigestJobDeliversToCoreMessages(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)
	noteID := insertNote(t, env.pool, uid, "Project alpha", "alpha")
	today := time.Now().UTC().Truncate(24 * time.Hour)
	mustExec(t, env.pool, `INSERT INTO commitments (user_id, note_id, text, direction, due, origin) VALUES ($1,$2,'Overdue task','mine',$3,'collected')`,
		uid, noteID, today.AddDate(0, 0, -1))
	mustExec(t, env.pool, `INSERT INTO commitments (user_id, text, direction, due, origin) VALUES ($1,'Today task','mine',$2,'chat')`, uid, today)
	mustExec(t, env.pool, `INSERT INTO commitments (user_id, text, direction, due, origin) VALUES ($1,'Owed to me','theirs',$2,'chat')`, uid, today)
	mustExec(t, env.pool, `INSERT INTO commitments (user_id, text, direction, origin) VALUES ($1,'Undated task','mine','chat')`, uid)

	job := func(kind string) (int, map[string]any) {
		return env.json(http.MethodPost, "/internal/v1/jobs/memory.digest", tok, map[string]any{
			"jobId": uuid.New(), "runId": uuid.New(), "kind": "memory.digest", "userId": uid, "payload": map[string]any{"kind": kind},
		})
	}
	status, out := job("digest_day")
	if status != http.StatusOK || out["result"] != "ok" || out["items"].(float64) != 3 || out["period"] != "day" {
		t.Fatalf("daily digest: %d %+v", status, out)
	}
	if gotPath != "/internal/v1/plugins/memory/messages" || gotAuth != "Bearer secret" || gotBody["userId"] != uid.String() {
		t.Fatalf("core delivery: path=%q auth=%q body=%+v", gotPath, gotAuth, gotBody)
	}
	if gotBody["title"] != "Daily digest" {
		t.Fatalf("title: %+v", gotBody["title"])
	}
	text := gotBody["text"].(string)
	if !strings.Contains(text, "Overdue task") || !strings.Contains(text, "Today task") || !strings.Contains(text, "Owed to me") || strings.Contains(text, "Undated task") {
		t.Fatalf("daily digest text: %q", text)
	}
	card := gotBody["card"].(map[string]any)
	if card["type"] != "digest" || card["period"] != "day" || len(card["items"].([]any)) != 3 {
		t.Fatalf("digest card: %+v", card)
	}

	status, out = job("digest_week")
	if status != http.StatusOK || out["items"].(float64) != 4 || out["period"] != "week" {
		t.Fatalf("weekly digest: %d %+v", status, out)
	}
	text = gotBody["text"].(string)
	if !strings.Contains(text, "Undated task") || gotBody["title"] != "Weekly digest" {
		t.Fatalf("weekly digest: title=%v text=%q", gotBody["title"], text)
	}

	if status, _ := env.request(http.MethodPost, "/internal/v1/jobs/memory.digest", tok, map[string]any{"kind": "memory.digest"}); status != http.StatusUnprocessableEntity {
		t.Fatalf("digest without user status %d", status)
	}
}

func TestCompactJobCompactsClosedDayNotes(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"{\"title\":\"Weekly summary\",\"summary\":\"Condensed summary\",\"topics\":[\"Alpha\"]}","costUsd":0.01}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)
	if status, _ := env.request(http.MethodPatch, "/settings/comm", tok, map[string]any{
		"model": map[string]any{"connectionId": "conn-1", "model": "chat-v1"}, "thinkingOff": true,
	}); status != http.StatusOK {
		t.Fatalf("settings status %d", status)
	}
	itemID := uuid.New()
	old1, old2 := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC), time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	var id1, id2 uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `INSERT INTO comm_notes (user_id,item_id,source,thread_key,day_key,title,summary,first_at,last_at,level)
		VALUES ($1,$2,'email','t1','2026-11-02','Day one','first summary',$3,$4,'day') RETURNING id`, uid, itemID, old1, old1).Scan(&id1); err != nil {
		t.Fatal(err)
	}
	if err := env.pool.QueryRow(context.Background(), `INSERT INTO comm_notes (user_id,item_id,source,thread_key,day_key,title,summary,first_at,last_at,level)
		VALUES ($1,$2,'email','t1','2026-11-03','Day two','second summary',$3,$4,'day') RETURNING id`, uid, itemID, old2, old2).Scan(&id2); err != nil {
		t.Fatal(err)
	}
	mustExec(t, env.pool, `INSERT INTO comm_settings (user_id, consent_at, notes_count) VALUES ($1, now(), 2) ON CONFLICT (user_id) DO UPDATE SET notes_count=2`, uid)
	mustExec(t, env.pool, `INSERT INTO comm_note_messages (user_id,note_id,message_id,author,sent_at,title,url) VALUES ($1,$2,'m1','Alice',$3,'Mail','https://example.test/m1')`, uid, id1, old1)
	mustExec(t, env.pool, `INSERT INTO commitments (user_id,note_id,text,direction,origin) VALUES ($1,$2,'Send the report','mine','collected')`, uid, id1)
	var personID uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `INSERT INTO comm_people (user_id,email,name) VALUES ($1,'alice@example.com','Alice') RETURNING id`, uid).Scan(&personID); err != nil {
		t.Fatal(err)
	}
	mustExec(t, env.pool, `INSERT INTO comm_note_tags (user_id,note_id,kind,tag_id) VALUES ($1,$2,'person',$3)`, uid, id1, personID)

	status, out := env.json(http.MethodPost, "/internal/v1/jobs/memory.compact", tok, map[string]any{
		"jobId": uuid.New(), "runId": uuid.New(), "kind": "memory.compact", "userId": uid, "payload": map[string]any{"limit": 10},
	})
	if status != http.StatusOK || out["result"] != "ok" || out["compacted"].(float64) != 1 || out["failed"].(float64) != 0 {
		t.Fatalf("compact job: %d %+v", status, out)
	}
	if gotPath != "/internal/v1/plugins/memory/models/chat" || gotAuth != "Bearer secret" || gotBody["connectionId"] != "conn-1" || gotBody["model"] != "chat-v1" || gotBody["thinkingOff"] != true {
		t.Fatalf("core chat call: path=%q auth=%q body=%+v", gotPath, gotAuth, gotBody)
	}
	var oldCount int
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_notes WHERE user_id=$1 AND id IN ($2,$3)`, uid, id1, id2).Scan(&oldCount); err != nil || oldCount != 0 {
		t.Fatalf("old day notes left: %d %v", oldCount, err)
	}
	var newID uuid.UUID
	var level, title, summary string
	if err := env.pool.QueryRow(context.Background(), `SELECT id, level, title, summary FROM comm_notes WHERE user_id=$1 AND thread_key='t1'`, uid).Scan(&newID, &level, &title, &summary); err != nil {
		t.Fatalf("new week note: %v", err)
	}
	if level != "week" || title != "Weekly summary" || summary != "Condensed summary" {
		t.Fatalf("new week note: %s %q %q", level, title, summary)
	}
	var messages, people, topics int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_messages WHERE user_id=$1 AND note_id=$2`, uid, newID).Scan(&messages)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_tags WHERE user_id=$1 AND note_id=$2 AND kind='person'`, uid, newID).Scan(&people)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_tags WHERE user_id=$1 AND note_id=$2 AND kind='topic'`, uid, newID).Scan(&topics)
	if messages != 1 || people != 1 || topics != 1 {
		t.Fatalf("copied data: messages=%d people=%d topics=%d", messages, people, topics)
	}
	var linked uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `SELECT note_id FROM commitments WHERE user_id=$1 AND text='Send the report'`, uid).Scan(&linked); err != nil || linked != newID {
		t.Fatalf("commitment link: %v %v", linked, err)
	}
	var notesCount int
	if err := env.pool.QueryRow(context.Background(), `SELECT notes_count FROM comm_settings WHERE user_id=$1`, uid).Scan(&notesCount); err != nil || notesCount != 1 {
		t.Fatalf("notes_count: %d %v", notesCount, err)
	}
}

func TestMeetingUploadAndAudio(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	tok := env.token(uid)
	upload := func(lang string) (int, map[string]any) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("title", "Weekly sync")
		_ = mw.WriteField("language", lang)
		_ = mw.WriteField("meetingAt", "2026-12-18T10:00:00Z")
		fw, _ := mw.CreateFormFile("file", "sync.mp3")
		_, _ = fw.Write([]byte("fake-audio-bytes"))
		_ = mw.Close()
		req, _ := http.NewRequest(http.MethodPost, env.server.URL+"/comm/meetings", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	status, out := upload("ru")
	if status != http.StatusAccepted {
		t.Fatalf("upload status %d: %+v", status, out)
	}
	meeting := out["meeting"].(map[string]any)
	id := meeting["id"].(string)
	if meeting["status"] != "queued" || meeting["language"] != "ru" || meeting["audioSize"].(float64) != 16 {
		t.Fatalf("uploaded meeting: %+v", meeting)
	}
	// Audio is served back for the player.
	req, _ := http.NewRequest(http.MethodGet, env.server.URL+"/comm/meetings/"+id+"/audio", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(raw) != "fake-audio-bytes" || resp.Header.Get("Content-Type") == "" {
		t.Fatalf("audio: status=%d body=%q type=%q", resp.StatusCode, string(raw), resp.Header.Get("Content-Type"))
	}
	// Cancelling removes the recording.
	if status, _ := env.request(http.MethodPost, "/comm/meetings/"+id+"/cancel", tok, nil); status != http.StatusNoContent {
		t.Fatalf("cancel status %d", status)
	}
	if status, _ := env.request(http.MethodGet, "/comm/meetings/"+id+"/audio", tok, nil); status != http.StatusNotFound {
		t.Fatalf("audio after cancel status %d", status)
	}
	if status, _ := upload("de"); status != http.StatusUnprocessableEntity {
		t.Fatalf("bad language status %d", status)
	}
}

func TestMeetingProcessingTranscribesAndSummarizes(t *testing.T) {
	var transcribeCalls, chatCalls int
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/v1/plugins/memory/meetings/transcribe":
			transcribeCalls++
			if r.Header.Get("Authorization") != "Bearer secret" {
				t.Errorf("transcribe auth: %s", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`{"text":"We agreed to ship the release","language":"ru","engine":"whisper","model":"small","duration":120}`))
		case "/internal/v1/plugins/memory/models/chat":
			chatCalls++
			_, _ = w.Write([]byte(`{"text":"{\"title\":\"Release sync\",\"summary\":\"Agreed to ship the release\",\"topics\":[\"Release\"]}","costUsd":0.01}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)
	if status, _ := env.request(http.MethodPatch, "/settings/comm", tok, map[string]any{
		"model": map[string]any{"connectionId": "conn-1", "model": "chat-v1"},
	}); status != http.StatusOK {
		t.Fatalf("settings status %d", status)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("title", "Sync")
	_ = mw.WriteField("language", "ru")
	fw, _ := mw.CreateFormFile("file", "sync.mp3")
	_, _ = fw.Write([]byte("fake-audio-bytes"))
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, env.server.URL+"/comm/meetings", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("upload status %d: %+v", resp.StatusCode, out)
	}
	id := out["meeting"].(map[string]any)["id"].(string)
	meetingID := uuid.MustParse(id)
	var status string
	var noteID *uuid.UUID
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := env.pool.QueryRow(context.Background(), `SELECT status, note_id FROM comm_meetings WHERE user_id=$1 AND id=$2`, uid, meetingID).Scan(&status, &noteID); err != nil {
			t.Fatal(err)
		}
		if status == "ready" || status == "failed" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if status != "ready" || noteID == nil || transcribeCalls != 1 || chatCalls != 1 {
		t.Fatalf("processed meeting: status=%s note=%v transcribe=%d chat=%d", status, noteID, transcribeCalls, chatCalls)
	}
	var title, summary, level string
	if err := env.pool.QueryRow(context.Background(), `SELECT title, summary, level FROM comm_notes WHERE id=$1`, *noteID).Scan(&title, &summary, &level); err != nil {
		t.Fatal(err)
	}
	if title != "Release sync" || summary != "Agreed to ship the release" || level != "meeting" {
		t.Fatalf("meeting note: %q %q %q", title, summary, level)
	}
	var topics int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_tags WHERE user_id=$1 AND note_id=$2 AND kind='topic'`, uid, *noteID).Scan(&topics)
	if topics != 1 {
		t.Fatalf("meeting topics: %d", topics)
	}
}

func TestMCPNoteSaveMasksSecrets(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	svcTok := env.tokenScope(uid, "service")
	mustExec(t, env.pool, `INSERT INTO comm_settings (user_id, consent_at) VALUES ($1, now())`, uid)
	status, out := env.json(http.MethodPost, "/mcp", svcTok, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "comm_note_save", "arguments": map[string]any{
			"threadKey": "t-mask", "dayKey": "2026-12-19", "title": "Доступ", "summary": "Пароль от стенда: Qwerty!2345, всё остальное в порядке",
		}},
	})
	if status != http.StatusOK || out["result"].(map[string]any)["isError"].(bool) {
		t.Fatalf("comm_note_save: %d %+v", status, out)
	}
	var summary string
	if err := env.pool.QueryRow(context.Background(), `SELECT summary FROM comm_notes WHERE user_id=$1 AND thread_key='t-mask'`, uid).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(summary, "Qwerty!2345") || !strings.Contains(summary, Masked) {
		t.Fatalf("secret not masked: %q", summary)
	}
}

func TestCollectJobProcessesBatchThroughModelAndSavesNote(t *testing.T) {
	collect.Register(&fakeSourceAdapter{})
	var sourceCalls, chatCalls int
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/sources/") && strings.HasSuffix(r.URL.Path, "/tools/read"):
			sourceCalls++
			_, _ = w.Write([]byte(`{"text":"From: alice@example.com\nWe agreed to send the report by 2026-12-31."}`))
		case strings.HasSuffix(r.URL.Path, "/models/chat"):
			chatCalls++
			_, _ = w.Write([]byte(`{"text":"{\"title\":\"Thread one\",\"summary\":\"Discussed release and report\",\"topics\":[\"Alpha\"],\"commitments\":[{\"text\":\"Send the report\",\"direction\":\"mine\",\"due\":\"2026-12-31\",\"basisMessageId\":\"m1\"}]}","costUsd":0.01}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)
	if status, _ := env.request(http.MethodPatch, "/settings/comm", tok, map[string]any{
		"model": map[string]any{"connectionId": "conn-1", "model": "chat-v1"},
	}); status != http.StatusOK {
		t.Fatalf("settings status %d", status)
	}
	itemID := uuid.New()
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, status, settings) VALUES ($1,'collect',true,'active',$2)`,
		uid, `{"sources":[{"itemId":"`+itemID.String()+`","source":"fakesrc"}],"interval":"1h","collectCommitments":true}`)
	status, out := env.json(http.MethodPost, "/internal/v1/jobs/memory.collect", tok, map[string]any{
		"jobId": uuid.New(), "runId": uuid.New(), "kind": "memory.collect", "userId": uid, "payload": map[string]any{"interval": "1h"},
	})
	if status != http.StatusOK || out["notes"].(float64) != 1 || out["commitments"].(float64) != 1 {
		t.Fatalf("collect job: %d %+v", status, out)
	}
	if sourceCalls != 1 || chatCalls != 1 {
		t.Fatalf("core calls: source=%d chat=%d", sourceCalls, chatCalls)
	}
	var noteID uuid.UUID
	var title, summary string
	if err := env.pool.QueryRow(context.Background(), `SELECT id, title, summary FROM comm_notes WHERE user_id=$1 AND thread_key='t1'`, uid).Scan(&noteID, &title, &summary); err != nil {
		t.Fatalf("collected note: %v", err)
	}
	if title != "Thread one" || summary != "Discussed release and report" {
		t.Fatalf("collected note: %q %q", title, summary)
	}
	var msgs, tags, cms int
	var state, cursor, pending string
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_messages WHERE user_id=$1 AND note_id=$2`, uid, noteID).Scan(&msgs)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_tags WHERE user_id=$1 AND note_id=$2`, uid, noteID).Scan(&tags)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM commitments WHERE user_id=$1 AND note_id=$2 AND origin='collected'`, uid, noteID).Scan(&cms)
	_ = env.pool.QueryRow(context.Background(), `SELECT status FROM comm_batches WHERE user_id=$1`, uid).Scan(&state)
	_ = env.pool.QueryRow(context.Background(), `SELECT COALESCE(cursor,''), COALESCE(pending_cursor,'') FROM comm_cursors WHERE user_id=$1 AND source='fakesrc'`, uid).Scan(&cursor, &pending)
	if msgs != 1 || tags < 1 || cms != 1 || state != "done" || cursor != "cur2" || pending != "" {
		t.Fatalf("collected state: msgs=%d tags=%d cms=%d batch=%s cursor=%q pending=%q", msgs, tags, cms, state, cursor, pending)
	}
	var noteDays, tagDays, pairDays, runs, created, sourceMsgs int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_note_days WHERE user_id=$1 AND note_id=$2`, uid, noteID).Scan(&noteDays)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_tag_days WHERE user_id=$1`, uid).Scan(&tagDays)
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_pair_days WHERE user_id=$1`, uid).Scan(&pairDays)
	_ = env.pool.QueryRow(context.Background(), `SELECT COALESCE(sum(runs),0)::int FROM comm_usage WHERE user_id=$1`, uid).Scan(&runs)
	_ = env.pool.QueryRow(context.Background(), `SELECT COALESCE(sum(created),0)::int FROM comm_usage_days WHERE user_id=$1`, uid).Scan(&created)
	_ = env.pool.QueryRow(context.Background(), `SELECT COALESCE(sum(messages),0)::int FROM comm_usage_source_days WHERE user_id=$1`, uid).Scan(&sourceMsgs)
	if noteDays != 1 || tagDays < 2 || pairDays < 1 || runs != 1 || created != 1 || sourceMsgs != 1 {
		t.Fatalf("collected aggregates: noteDays=%d tagDays=%d pairDays=%d runs=%d created=%d sourceMessages=%d", noteDays, tagDays, pairDays, runs, created, sourceMsgs)
	}
}

func TestReconcileTaskJobsAfterMigration(t *testing.T) {
	var mu sync.Mutex
	var calls []map[string]any
	jobID := uuid.New()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"` + jobID.String() + `"}`))
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, status, settings) VALUES
		($1,'collect',true,'active','{"interval":"1h"}'),
		($1,'digest_week',true,'paused','{"weekday":1,"time":"09:00"}')`, uid)
	NewServer(env.cfg, env.pool).reconcileTaskJobs(context.Background())
	if len(calls) != 1 || calls[0]["kind"] != "memory.collect" || calls[0]["userId"] != uid.String() {
		t.Fatalf("reconcile calls: %+v", calls)
	}
	var jobIDGot *uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `SELECT job_id FROM memory_tasks WHERE user_id=$1 AND kind='collect'`, uid).Scan(&jobIDGot); err != nil || jobIDGot == nil || *jobIDGot != jobID {
		t.Fatalf("reconciled job id: %v %v", jobIDGot, err)
	}
	var pausedJob *uuid.UUID
	if err := env.pool.QueryRow(context.Background(), `SELECT job_id FROM memory_tasks WHERE user_id=$1 AND kind='digest_week'`, uid).Scan(&pausedJob); err != nil || pausedJob != nil {
		t.Fatalf("paused task must not get a job: %v %v", pausedJob, err)
	}
}

func TestReconcileReactivatesErroredTaskJob(t *testing.T) {
	jobID := uuid.New()
	var mu sync.Mutex
	var patched []map[string]any
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/internal/v1/plugins/memory/jobs/"+jobID.String():
			_, _ = w.Write([]byte(`{"id":"` + jobID.String() + `","state":"error"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/internal/v1/plugins/memory/jobs/"+jobID.String():
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			patched = append(patched, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			t.Fatalf("unexpected core call: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, status, settings, job_id) VALUES
		($1,'collect',true,'active','{"interval":"1h"}',$2)`, uid, jobID)
	NewServer(env.cfg, env.pool).reconcileTaskJobs(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if len(patched) != 1 || patched[0]["state"] != "active" || patched[0]["schedule"] != "0 * * * *" {
		t.Fatalf("reactivated job calls: %+v", patched)
	}
}

func TestMutedGroupsUsesSourceProxy(t *testing.T) {
	var gotPath, gotAuth string
	var gotArgs map[string]any
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		var in struct {
			Args json.RawMessage `json:"args"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		_ = json.Unmarshal(in.Args, &gotArgs)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"text": `{"chats":[{"chat_sn":"1@chat.agent","name":"Alerts","notifications_enabled":false},{"chat_sn":"2@chat.agent","name":"General","notifications_enabled":true}],"next_cursor":""}`})
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)
	if status, _ := env.request(http.MethodPut, "/comm/consent", tok, map[string]any{"accepted": true}); status != http.StatusNoContent {
		t.Fatalf("consent status %d", status)
	}
	itemID := uuid.New()
	status, out := env.json(http.MethodGet, "/comm/sources/"+itemID.String()+"/muted-groups?q=alert", tok, nil)
	if status != http.StatusOK {
		t.Fatalf("muted groups: %d %+v", status, out)
	}
	items := out["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["chatSn"] != "1@chat.agent" || items[0].(map[string]any)["name"] != "Alerts" {
		t.Fatalf("muted groups answer: %+v", out)
	}
	if gotPath != "/internal/v1/plugins/memory/sources/"+itemID.String()+"/tools/messenger-list-chats" || gotAuth != "Bearer secret" {
		t.Fatalf("core call: %s %s", gotPath, gotAuth)
	}
	if gotArgs["name_query"] != "alert" {
		t.Fatalf("source args: %+v", gotArgs)
	}
	if status, _ := env.request(http.MethodGet, "/comm/sources/not-a-uuid/muted-groups", tok, nil); status != http.StatusBadRequest {
		t.Fatalf("bad item status %d", status)
	}
}

func TestCollectorServiceAgentSyncAndHistory(t *testing.T) {
	var mu sync.Mutex
	var syncBody map[string]any
	var syncAuth string
	var emailsAuth string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/internal/v1/plugins/memory/service-agents/memory-collector/model":
			syncAuth = r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&syncBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/internal/v1/plugins/memory/users/emails":
			emailsAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"emails":{"11111111-1111-1111-1111-111111111111":"collector@example.org"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer core.Close()
	env := testEnvWith(t, func(c *Config) { c.CoreURL = core.URL; c.Secret = "test-secret" })
	uid := uuid.New()
	tok := env.token(uid)
	connID := uuid.New().String()
	status, st := env.json(http.MethodPatch, "/settings/comm", tok, map[string]any{
		"model": map[string]any{"connectionId": connID, "model": "deepseek-v4-flash"},
	})
	if status != http.StatusOK {
		t.Fatalf("patch settings: %d %+v", status, st)
	}
	if _, ok := st["compactModel"]; ok {
		t.Fatalf("compactModel must not be configurable: %+v", st)
	}
	mu.Lock()
	gotBody, gotAuth := syncBody, syncAuth
	mu.Unlock()
	if gotBody["connectionId"] != connID || gotBody["model"] != "deepseek-v4-flash" || gotAuth != "Bearer test-secret" {
		t.Fatalf("core service agent sync: auth=%q body=%+v", gotAuth, gotBody)
	}

	// The run history of the collector is served to the core service agent page.
	runID := uuid.New()
	collector := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	mustExec(t, env.pool, `INSERT INTO memory_tasks (user_id, kind, enabled, settings, task_id) VALUES ($1,'collect',true,'{}',$2)`, collector, uuid.New())
	mustExec(t, env.pool, `INSERT INTO memory_task_runs (id, task_id, user_id, status, summary, started_at, finished_at)
		VALUES ($1,$2,$3,'succeeded','messages:2 notes:1',now()-interval '2 minutes',now())`, runID, uuid.New(), collector)
	internalTok := env.tokenScope(uuid.Nil, "internal")
	status, hist := env.json(http.MethodGet, "/internal/v1/service-agent-runs/memory-collector?limit=20", internalTok, nil)
	if status != http.StatusOK {
		t.Fatalf("runs: %d %+v", status, hist)
	}
	items := hist["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("runs items: %+v", items)
	}
	item := items[0].(map[string]any)
	if item["agent"] != "memory-collector" || item["initiator"] != "collector@example.org" || item["summary"] != "messages:2 notes:1" {
		t.Fatalf("run item: %+v", item)
	}
	mu.Lock()
	ea := emailsAuth
	mu.Unlock()
	if ea != "Bearer test-secret" {
		t.Fatalf("emails auth: %q", ea)
	}
	status, stats := env.json(http.MethodGet, "/internal/v1/service-agent-stats/memory-collector", internalTok, nil)
	if status != http.StatusOK || stats["runsWeek"].(float64) != 1 || stats["failedWeek"].(float64) != 0 {
		t.Fatalf("stats: %d %+v", status, stats)
	}
	if status, _ := env.request(http.MethodGet, "/internal/v1/service-agent-runs/unknown", internalTok, nil); status != http.StatusNotFound {
		t.Fatalf("unknown agent status: %d", status)
	}
}
