package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/GreenOnGrey/nabu-plugin-memory/migrations"
)

func LoadConfig() Config {
	addr := strings.TrimSpace(os.Getenv("HTTP_ADDR"))
	if addr == "" {
		addr = ":8080"
	}
	return Config{DatabaseURL: os.Getenv("DATABASE_URL"), Addr: addr, Version: os.Getenv("PLUGIN_VERSION"),
		CoreURL: strings.TrimRight(os.Getenv("NABU_CORE_URL"), "/"), JWKSURL: os.Getenv("NABU_JWKS_URL"),
		PublicAPIURL: strings.TrimRight(os.Getenv("NABU_PUBLIC_API_URL"), "/"), WebDir: envOr("WEB_DIR", "/web")}
}

// Manifest is served at GET /plugin/manifest (FTR.NAB.PLG-0001 tech §3).
func (c Config) Manifest() map[string]any {
	return map[string]any{
		"id": "memory", "name": "Memory", "version": versionOr(c.Version),
		"apiVersion": "1",
		"ui": map[string]any{
			"entry": "/plugins/memory/ui/remoteEntry.js", "uiKit": "1.30.1",
			"sections":      []map[string]any{{"key": "memory", "labelKey": "nav.memory", "icon": "brain", "order": 20}},
			"adminSections": []map[string]any{{"key": "memory-admin", "labelKey": "admin.comm.title", "icon": "brain"}},
		},
		"mcp":           map[string]any{"url": "/mcp"},
		"jobKinds":      []map[string]any{{"kind": "memory.collect", "timeoutSec": 3600, "maxAttempts": 3}, {"kind": "memory.digest", "timeoutSec": 600, "maxAttempts": 3}, {"kind": "memory.compact", "timeoutSec": 1800, "maxAttempts": 2}, {"kind": "memory.embed", "timeoutSec": 600, "maxAttempts": 2}},
		"serviceAgents": []string{"memory-collector"},
		"lifecycle":     map[string]any{"userData": true},
		"capabilities":  []string{"models", "mcp", "space"},
	}
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func versionOr(v string) string {
	if v == "" {
		return "dev"
	}
	return v
}

// Migrate applies the plugin migrations to its own database.
func Migrate(ctx context.Context, dsn string) error {
	if dsn == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	db, err := goose.OpenDBWithDriver("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.UpContext(ctx, db, ".")
}

// Run serves the plugin HTTP API: Manifest, MCP, jobs, lifecycle events and UI.
func Run(ctx context.Context, cfg Config) error {
	if cfg.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("postgres: %w", err)
	}
	store := &MemoryStore{Pool: pool}
	comm := &CommStore{Pool: pool}
	r := chi.NewRouter()
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	r.Get("/plugin/manifest", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, cfg.Manifest()) })
	r.Group(func(r chi.Router) {
		r.Use(authenticate(cfg))
		r.Post("/mcp", func(w http.ResponseWriter, r *http.Request) { handleMCP(w, r, store) })
		r.Get("/memories", handle(store.ListHTTP))
		r.Post("/memories", handle(store.AddHTTP))
		r.Patch("/memories/{id}", handle(store.UpdateHTTP))
		r.Delete("/memories/{id}", handle(store.DeleteHTTP))
		r.Delete("/memories", handle(store.ClearHTTP))
		r.Get("/comm/state", handle(comm.CommStateHTTP))
		r.Put("/comm/consent", handle(comm.ConsentHTTP))
		r.Delete("/comm", handle(comm.DeleteAllHTTP))
		r.Get("/comm/meetings", handle(comm.MeetingsHTTP))
		r.Post("/comm/meetings", handle(comm.MeetingsHTTP))
		r.Get("/channels", handle(comm.ChannelsHTTP))
		r.Get("/memory-tasks", handle(comm.TasksHTTP))
		r.Patch("/memory-tasks/{kind}", handle(comm.PatchTaskHTTP))
		r.Get("/memory-tasks/intervals", handle(store.GetIntervalsHTTP))
		r.Put("/memory-tasks/intervals", handle(store.PutIntervalsHTTP))
		r.Get("/comm/sources", handle(comm.AdminSourcesHTTP))
		r.Get("/comm/people", handle(comm.TagsHTTP("person")))
		r.Get("/comm/topics", handle(comm.TagsHTTP("topic")))
		r.Get("/comm/graph", handle(comm.GraphHTTP))
		r.Get("/settings/comm", handle(store.GetSettingsHTTP))
		r.Patch("/settings/comm", handle(store.PatchSettingsHTTP))
		r.Get("/comm/notes", handle(comm.ListNotesHTTP))
		r.Get("/comm/notes/{id}", handle(comm.GetNoteHTTP))
		r.Patch("/comm/notes/{id}", handle(comm.PatchNoteHTTP))
		r.Delete("/comm/notes/{id}", handle(comm.DeleteNoteHTTP))
		r.Get("/commitments", handle(comm.ListCommitmentsHTTP))
		r.Patch("/commitments/{id}", handle(comm.PatchCommitmentHTTP))
		r.Post("/internal/v1/events", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, map[string]any{"ok": true})
		})
		r.Post("/internal/v1/jobs/{kind}", func(w http.ResponseWriter, r *http.Request) {
			logs(r.Context()).Info("plugin job", "kind", chi.URLParam(r, "kind"))
			writeJSON(w, map[string]any{"result": "ok"})
		})
	})
	r.Get("/state", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, map[string]any{"available": true}) })
	if st, err := os.Stat(cfg.WebDir); err == nil && st.IsDir() {
		files := http.StripPrefix("/plugins/memory/ui/", http.FileServer(http.Dir(cfg.WebDir)))
		r.Handle("/plugins/memory/ui/*", files)
	}
	srv := &http.Server{Addr: cfg.Addr, Handler: r, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	slog.Info("memory plugin listening", "addr", cfg.Addr)
	err = srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func logs(ctx context.Context) *slog.Logger { return slog.Default() }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func authenticate(cfg Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, err := verifyToken(r.Context(), cfg, bearer(r))
			if err != nil {
				http.Error(w, `{"error":{"code":"unauthorized","message":"invalid plugin token"}}`, http.StatusUnauthorized)
				return
			}
			ctx := context.WithValue(r.Context(), claimsKey{}, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

type claimsKey struct{}

func claimsFrom(ctx context.Context) *CoreClaims {
	c, _ := ctx.Value(claimsKey{}).(*CoreClaims)
	return c
}

func handle(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			status := http.StatusBadRequest
			if e, ok := err.(interface{ StatusCode() int }); ok {
				status = e.StatusCode()
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "invalid_request", "message": err.Error()}})
		}
	}
}

// handleMCP serves the memory_save, memory_search and memory_delete tools.
func handleMCP(w http.ResponseWriter, r *http.Request, store *MemoryStore) {
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "parse error"}})
		return
	}
	uid := userID(claimsFrom(r.Context()))
	result := any(nil)
	switch req.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}}, "serverInfo": map[string]any{"name": "nabu-plugin-memory", "version": "1.0.0"}}
	case "tools/list":
		result = map[string]any{"tools": []map[string]any{
			{"name": "memory_save", "description": "Save a durable fact or preference of the user to long-term memory.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}, "pinned": map[string]any{"type": "boolean"}}, "required": []string{"text"}}},
			{"name": "memory_search", "description": "Search the user's long-term memory by words.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}, "required": []string{"query"}}},
			{"name": "memory_delete", "description": "Delete a record of the user's memory by id.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}, "required": []string{"id"}}},
		}}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		text, isErr := store.MCPCall(r.Context(), uid, p.Name, p.Arguments)
		result = map[string]any{"content": []map[string]string{{"type": "text", "text": text}}, "isError": isErr}
	default:
		writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
		return
	}
	if req.ID == nil {
		req.ID = json.RawMessage(`null`)
	}
	writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

var _ = uuid.Nil
