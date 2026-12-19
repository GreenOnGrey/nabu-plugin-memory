package plugin

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testEnv struct {
	t      *testing.T
	dsn    string
	pool   *pgxpool.Pool
	cfg    Config
	server *httptest.Server
	key    ed25519.PrivateKey
	kid    string
	core   *httptest.Server
}

func testEnvWith(t *testing.T, mutate func(*Config)) *testEnv {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	resetDB(t, pool)

	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	kid := "test-key"
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "OKP", "crv": "Ed25519", "kid": kid,
			"x": base64.RawURLEncoding.EncodeToString(pub),
		}}})
	}))
	t.Cleanup(jwks.Close)
	cfg := Config{JWKSURL: jwks.URL, Secret: "test-secret", WebDir: t.TempDir()}
	if mutate != nil {
		mutate(&cfg)
	}
	env := &testEnv{t: t, dsn: dsn, pool: pool, cfg: cfg, key: priv, kid: kid}
	env.start()
	return env
}

func (e *testEnv) start() {
	e.t.Helper()
	if e.server != nil {
		e.server.Close()
	}
	e.server = httptest.NewServer(NewServer(e.cfg, e.pool).Handler())
	e.t.Cleanup(e.server.Close)
}

func resetDB(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `TRUNCATE TABLE
		memories, comm_settings, comm_cursors, comm_batches, comm_batch_reads, comm_notes,
		comm_note_messages, comm_note_tags, comm_people, comm_topics, commitments,
		comm_tombstones, comm_skipped, comm_usage, comm_usage_days, comm_usage_source_days,
		comm_level_days, comm_compact_state, comm_note_days, comm_tag_days, comm_pair_days,
		comm_tag_removals, comm_meeting_audio, comm_meetings, comm_note_vectors, plugin_settings, memory_tasks,
		plugin_user_state, memory_task_runs, memory_migration_ledger CASCADE`)
	if err != nil {
		t.Fatalf("reset db: %v", err)
	}
}

func (e *testEnv) token(uid uuid.UUID) string {
	return e.tokenScope(uid, "memory")
}

func (e *testEnv) tokenScope(uid uuid.UUID, scopes ...string) string {
	e.t.Helper()
	header, _ := json.Marshal(map[string]any{"alg": "EdDSA", "kid": e.kid, "typ": "JWT"})
	claims, _ := json.Marshal(CoreClaims{Sub: "user:" + uid.String(), Aud: "nabu:plugin:memory", Uid: uid.String(),
		Exp: time.Now().Add(time.Hour).Unix(), Scope: scopes})
	h := base64.RawURLEncoding.EncodeToString(header)
	p := base64.RawURLEncoding.EncodeToString(claims)
	sig := ed25519.Sign(e.key, []byte(h+"."+p))
	return h + "." + p + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (e *testEnv) request(method, path, token string, body any) (int, []byte) {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			rdr = strings.NewReader(v)
		case []byte:
			rdr = bytes.NewReader(v)
		default:
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, e.server.URL+path, rdr)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func (e *testEnv) json(method, path, token string, body any) (int, map[string]any) {
	e.t.Helper()
	status, raw := e.request(method, path, token, body)
	var out map[string]any
	if len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return status, out
}

func mustStatus(t *testing.T, got, want int, body []byte) {
	t.Helper()
	if got != want {
		t.Fatalf("status %d, want %d: %s", got, want, string(body))
	}
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec: %v", err)
	}
}

func insertNote(t *testing.T, pool *pgxpool.Pool, uid uuid.UUID, title, summary string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(context.Background(), `INSERT INTO comm_notes (user_id, item_id, source, thread_key, day_key, title, summary, first_at, last_at)
		VALUES ($1,$2,'email',$3,'2026-12-18',$4,$5,now(),now()) RETURNING id`,
		uid, uuid.New(), "thread-"+uuid.NewString(), title, summary).Scan(&id)
	if err != nil {
		t.Fatalf("insert note: %v", err)
	}
	return id
}
