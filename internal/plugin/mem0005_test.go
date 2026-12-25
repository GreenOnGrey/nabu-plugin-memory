package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/GreenOnGrey/nabu-plugin-memory/internal/collect"
)

func addTestPerson(t *testing.T, env *testEnv, uid uuid.UUID, name, email string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	tx, err := env.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	id, err := upsertPerson(ctx, tx, uid, email, name)
	if err != nil {
		t.Fatalf("upsertPerson: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return id
}

func addTestNote(t *testing.T, env *testEnv, uid uuid.UUID, title, summary, topic string, at time.Time, people ...uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	err := env.pool.QueryRow(ctx, `INSERT INTO comm_notes
		(user_id,item_id,source,thread_key,day_key,title,summary,first_at,last_at,time_precision,level)
		VALUES ($1,$2,'gmail',$3,'',$4,$5,$6,$6,'minute','thread') RETURNING id`,
		uid, uuid.New(), "t-"+uuid.NewString(), title, summary, at).Scan(&id)
	if err != nil {
		t.Fatalf("insert note: %v", err)
	}
	for _, p := range people {
		mustExec(t, env.pool, `INSERT INTO comm_note_tags (user_id,note_id,kind,tag_id) VALUES ($1,$2,'person',$3)`, uid, id, p)
	}
	if topic != "" {
		var tid uuid.UUID
		if err := env.pool.QueryRow(ctx, `INSERT INTO comm_topics (user_id,name,name_key) VALUES ($1,$2,$3)
			ON CONFLICT (user_id,name_key) DO UPDATE SET name=comm_topics.name RETURNING id`, uid, topic, looseKey(topic)).Scan(&tid); err != nil {
			t.Fatal(err)
		}
		mustExec(t, env.pool, `INSERT INTO comm_note_tags (user_id,note_id,kind,tag_id) VALUES ($1,$2,'topic',$3)`, uid, id, tid)
	}
	return id
}

func TestFactsFullTextSearch(t *testing.T) {
	env := testEnvWith(t, nil)
	uid, other := uuid.New(), uuid.New()
	tok, otherTok := env.token(uid), env.token(other)
	for _, text := range []string{
		"Любит договорённости с командой",
		"Отчёт по релизу отправлен в пятницу",
		"Договорённости по релизу обсудили вчера",
		"Ёлка наряжена в офисе",
	} {
		if status, _ := env.request(http.MethodPost, "/memories", tok, map[string]any{"text": text}); status != http.StatusOK {
			t.Fatalf("add fact: %d", status)
		}
	}
	if status, _ := env.request(http.MethodPost, "/memories", otherTok, map[string]any{"text": "Чужой отчёт по релизу"}); status != http.StatusOK {
		t.Fatalf("add other fact: %d", status)
	}
	count := func(q string, token string) (int, map[string]any) {
		t.Helper()
		status, out := env.json(http.MethodGet, "/memories?q="+q, token, nil)
		if status != http.StatusOK {
			t.Fatalf("search %q: %d %+v", q, status, out)
		}
		return int(out["total"].(float64)), out
	}
	if n, _ := count("договорённость", tok); n != 2 {
		t.Fatalf("word form search: %d", n)
	}
	if n, _ := count("елка", tok); n != 1 {
		t.Fatalf("yo folding: %d", n)
	}
	if n, _ := count("отчёт%20релиз", tok); n != 1 {
		t.Fatalf("all words search: %d", n)
	}
	if n, _ := count("отчёт%20отпуск", tok); n != 0 {
		t.Fatalf("missing word must fail: %d", n)
	}
	if n, _ := count("договор", tok); n != 2 {
		t.Fatalf("last word prefix: %d", n)
	}
	if n, _ := count("договор%20релиз", tok); n != 0 {
		t.Fatalf("earlier word must not be prefix: %d", n)
	}
	_, out := count("релиз", otherTok)
	if int(out["total"].(float64)) != 1 {
		t.Fatalf("isolation: %+v", out)
	}
	status, page := env.json(http.MethodGet, "/memories?q=релиз&limit=1&offset=0", tok, nil)
	if status != http.StatusOK || len(page["items"].([]any)) != 1 || page["nextOffset"].(float64) != 1 || int(page["total"].(float64)) != 2 {
		t.Fatalf("pagination: %d %+v", status, page)
	}
	mcp := func(method string, params any) map[string]any {
		t.Helper()
		_, o := env.json(http.MethodPost, "/mcp", tok, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		return o
	}
	search := mcp("tools/call", map[string]any{"name": "memory_search", "arguments": map[string]any{"query": "отчёт релиз", "limit": 10}})
	text := search["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `"total":1`) || !strings.Contains(text, "Отчёт по релизу") {
		t.Fatalf("mcp search: %s", text)
	}
}

func TestPeopleMergeAndCard(t *testing.T) {
	env := testEnvWith(t, nil)
	uid, other := uuid.New(), uuid.New()
	tok := env.token(uid)
	anna := addTestPerson(t, env, uid, "Анна Смирнова", "a.smirnova@example.com")
	anna2 := addTestPerson(t, env, uid, "Смирнова Анна", "anna.smirnova@old.example")
	ivan := addTestPerson(t, env, uid, "Иван Петров", "ivan@example.com")
	now := time.Now().UTC()
	addTestNote(t, env, uid, "Релиз", "Обсудили релиз 2.4", "Бюджет", now.Add(-time.Hour), anna)
	addTestNote(t, env, uid, "Бюджет", "Согласовали бюджет", "Бюджет", now.Add(-24*time.Hour), anna)
	addTestNote(t, env, uid, "Поставка", "Сроки поставки", "Поставка", now, ivan)
	status, page := env.json(http.MethodGet, "/people", tok, nil)
	if status != http.StatusOK || len(page["items"].([]any)) != 2 {
		t.Fatalf("people list: %d %+v", status, page)
	}
	status, empty := env.json(http.MethodGet, "/people?q=несуществующий", tok, nil)
	if status != http.StatusOK || empty["items"] == nil || len(empty["items"].([]any)) != 0 {
		t.Fatalf("empty people search: %d %+v", status, empty)
	}
	status, card := env.json(http.MethodGet, "/people/"+anna.String(), tok, nil)
	if status != http.StatusOK || len(card["suggestions"].([]any)) != 1 {
		t.Fatalf("person card: %d %+v", status, card)
	}
	sug := card["suggestions"].([]any)[0].(map[string]any)
	if sug["reason"] != "same_name" {
		t.Fatalf("suggestion: %+v", sug)
	}
	if status, patched := env.json(http.MethodPatch, "/people/"+anna.String(), tok, map[string]any{"name": "Анна С."}); status != http.StatusOK || patched["name"] != "Анна С." {
		t.Fatalf("patch name: %d %+v", status, patched)
	}
	// After the rename the old name is still an identity, so the similar contact is still offered.
	status, merged := env.json(http.MethodPost, "/people/"+anna.String()+"/merge", tok, map[string]any{"otherId": anna2.String()})
	if status != http.StatusOK || merged["primaryId"] != anna.String() {
		t.Fatalf("merge: %d %+v", status, merged)
	}
	if status, _ := env.request(http.MethodGet, "/people/"+anna2.String(), tok, nil); status != http.StatusNotFound {
		t.Fatalf("merged contact must be gone: %d", status)
	}
	status, card = env.json(http.MethodGet, "/people/"+anna.String(), tok, nil)
	if status != http.StatusOK || len(card["emails"].([]any)) != 2 || int(card["counts"].(map[string]any)["notes"].(float64)) != 2 {
		t.Fatalf("merged card: %d %+v", status, card)
	}
	// A future message with the old email resolves to the surviving contact.
	ctx := context.Background()
	tx, _ := env.pool.Begin(ctx)
	got, err := upsertPerson(ctx, tx, uid, "anna.smirnova@old.example", "Анна Смирнова")
	if err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback(ctx)
	if got != anna {
		t.Fatalf("old email resolved to %s, want %s", got, anna)
	}
	if status, _ := env.request(http.MethodGet, "/people/"+anna.String(), env.token(other), nil); status != http.StatusNotFound {
		t.Fatalf("other user must not see the person: %d", status)
	}
}

func TestPersonReviewJobAndRefresh(t *testing.T) {
	var calls int
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models/chat") {
			calls++
			_, _ = w.Write([]byte(`{"text":"{\"summary\":\"Обсуждаете релиз и бюджет.\"}","costUsd":0.01}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer core.Close()
	env := testEnvWith(t, func(cfg *Config) { cfg.CoreURL = core.URL; cfg.Secret = "secret" })
	uid := uuid.New()
	tok := env.token(uid)
	if status, _ := env.request(http.MethodPatch, "/settings/comm", tok, map[string]any{
		"model": map[string]any{"connectionId": "c1", "model": "m1"},
	}); status != http.StatusOK {
		t.Fatalf("model settings: %d", status)
	}
	anna := addTestPerson(t, env, uid, "Анна Смирнова", "anna@example.com")
	note := addTestNote(t, env, uid, "Релиз", "Обсудили релиз 2.4", "Релиз", time.Now().UTC(), anna)
	var pending int
	if err := env.pool.QueryRow(context.Background(), `SELECT count(*) FROM comm_person_reviews WHERE user_id=$1 AND person_id=$2 AND status='pending'`, uid, anna).Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("trigger must request review: %d %v", pending, err)
	}
	status, job := env.json(http.MethodPost, "/internal/v1/jobs/memory.review", tok, map[string]any{"kind": "memory.review", "payload": map[string]any{}})
	if status != http.StatusOK || job["processed"].(float64) != 1 {
		t.Fatalf("review job: %d %+v", status, job)
	}
	_, card := env.json(http.MethodGet, "/people/"+anna.String(), tok, nil)
	review := card["review"].(map[string]any)
	if review["status"] != "ready" || !strings.Contains(review["summary"].(string), "релиз") {
		t.Fatalf("review card: %+v", review)
	}
	mustExec(t, env.pool, `UPDATE comm_notes SET summary='Обсудили релиз и перенос срока' WHERE user_id=$1 AND id=$2`, uid, note)
	if status, _ := env.request(http.MethodPost, "/people/"+anna.String()+"/review/refresh", tok, nil); status != http.StatusAccepted {
		t.Fatalf("refresh status: %d", status)
	}
	if status, _ := env.request(http.MethodPost, "/internal/v1/jobs/memory.review", tok, map[string]any{"kind": "memory.review"}); status != http.StatusOK {
		t.Fatalf("second review job: %d", status)
	}
	if calls != 2 {
		t.Fatalf("model calls: %d", calls)
	}
}

func TestCollectCommitmentsSettingAndBatchGate(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	tok := env.token(uid)
	_, tasks := env.json(http.MethodGet, "/memory-tasks", tok, nil)
	collectTask := tasks["items"].([]any)[0].(map[string]any)
	if collectTask["settings"].(map[string]any)["collectCommitments"] != false {
		t.Fatalf("default commitment switch: %+v", collectTask)
	}
	status, patched := env.json(http.MethodPatch, "/memory-tasks/collect", tok, map[string]any{"settings": map[string]any{"collectCommitments": true}})
	if status != http.StatusOK || patched["settings"].(map[string]any)["collectCommitments"] != true {
		t.Fatalf("enable commitments: %d %+v", status, patched)
	}
	status, badOut := env.json(http.MethodPatch, "/memory-tasks/collect", tok, map[string]any{"settings": map[string]any{"collectCommitments": "yes"}})
	if status != http.StatusUnprocessableEntity || badOut["error"].(map[string]any)["code"] != "invalid_collect_commitments" {
		t.Fatalf("bad switch: %d %+v", status, badOut)
	}
	// A batch snapshot with the switch off saves the note but no commitment.
	batch := queueBatch{id: uuid.New(), itemID: uuid.New(), source: "gmail", threads: []collect.Thread{{Key: "t1"}}}
	thread := collect.Thread{Key: "t1", Messages: []collect.Msg{{ID: "m1", SentAt: &[]time.Time{time.Now().UTC()}[0]}}}
	note := collectedNote{Title: "Тема", Summary: "Обсуждение", Topics: nil, Commitments: []collectedCommitment{{Text: "Пришлю отчёт", Direction: "mine", BasisMessageID: "m1"}}}
	if _, cms, _, err := envServer(env).comm.saveCollected(context.Background(), uid, batch, thread, note); err != nil || cms != 0 {
		t.Fatalf("off batch saved commitments: %d %v", cms, err)
	}
	batch.collectCommitments = true
	note.Title = "Тема 2"
	thread.Key = "t2"
	thread.Messages[0].ID = "m2"
	note.Commitments[0].BasisMessageID = "m2"
	if _, cms, _, err := envServer(env).comm.saveCollected(context.Background(), uid, batch, thread, note); err != nil || cms != 1 {
		t.Fatalf("on batch did not save commitment: %d %v", cms, err)
	}
}

func envServer(env *testEnv) *Server { return NewServer(env.cfg, env.pool) }

func TestBulkCompleteCommitments(t *testing.T) {
	env := testEnvWith(t, nil)
	uid := uuid.New()
	tok := env.token(uid)
	note := addTestNote(t, env, uid, "Задачи", "Тексты", "", time.Now().UTC())
	ids := map[string]uuid.UUID{}
	for i, dir := range []string{"mine", "theirs", "theirs"} {
		var id uuid.UUID
		err := env.pool.QueryRow(context.Background(), `INSERT INTO commitments (user_id,note_id,text,direction,origin)
			VALUES ($1,$2,$3,$4,'collected') RETURNING id`, uid, note, "Задача "+string(rune('A'+i)), dir).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		ids[dir+string(rune('0'+i))] = id
	}
	status, prev := env.json(http.MethodPost, "/commitments/complete/preview", tok, map[string]any{"direction": "theirs"})
	if status != http.StatusOK || prev["count"].(float64) != 2 {
		t.Fatalf("preview: %d %+v", status, prev)
	}
	status, conflict := env.json(http.MethodPost, "/commitments/complete", tok, map[string]any{"direction": "theirs", "expectedCount": 1})
	if status != http.StatusConflict || conflict["error"].(map[string]any)["code"] != "selection_changed" || conflict["error"].(map[string]any)["details"].(map[string]any)["currentCount"].(float64) != 2 {
		t.Fatalf("conflict: %d %+v", status, conflict)
	}
	var open int
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM commitments WHERE user_id=$1 AND state='open'`, uid).Scan(&open)
	if open != 3 {
		t.Fatalf("conflict changed rows: %d open", open)
	}
	status, done := env.json(http.MethodPost, "/commitments/complete", tok, map[string]any{"direction": "theirs", "expectedCount": 2})
	if status != http.StatusOK || done["completed"].(float64) != 2 {
		t.Fatalf("complete: %d %+v", status, done)
	}
	_ = env.pool.QueryRow(context.Background(), `SELECT count(*) FROM commitments WHERE user_id=$1 AND direction='mine' AND state='open'`, uid).Scan(&open)
	if open != 1 {
		t.Fatalf("mine must stay open: %d", open)
	}
	var one uuid.UUID
	for k, id := range ids {
		if strings.HasPrefix(k, "theirs") {
			one = id
			break
		}
	}
	if status, _ := env.request(http.MethodPatch, "/commitments/"+one.String(), tok, map[string]any{"state": "open"}); status != http.StatusOK {
		t.Fatalf("reopen: %d", status)
	}
}

var _ = json.Marshal
var _ = pgx.ErrNoRows
