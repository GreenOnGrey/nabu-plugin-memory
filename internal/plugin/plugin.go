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
		PublicAPIURL: strings.TrimRight(os.Getenv("NABU_PUBLIC_API_URL"), "/"), WebDir: envOr("WEB_DIR", "/web"),
		Secret: os.Getenv("PLUGIN_SECRET")}
}

// Manifest is served at GET /plugin/manifest (FTR.NAB.PLG-0001 tech §3).
func (c Config) Manifest() map[string]any {
	return map[string]any{
		"id": "memory", "name": "Memory", "version": versionOr(c.Version),
		"apiVersion": "1",
		"ui": map[string]any{
			"entry": "/plugins/memory/ui/remoteEntry.js", "uiKit": "1.46.0",
			"sections":      []map[string]any{{"key": "memory", "labelKey": "nav.memory", "icon": "brain", "order": 20}},
			"adminSections": []map[string]any{{"key": "memory-admin", "labelKey": "admin.comm.title", "icon": "brain"}},
		},
		"mcp":           map[string]any{"url": "/mcp"},
		"jobKinds":      []map[string]any{{"kind": "memory.collect", "timeoutSec": 3600, "maxAttempts": 3}, {"kind": "memory.digest", "timeoutSec": 600, "maxAttempts": 3}, {"kind": "memory.compact", "timeoutSec": 1800, "maxAttempts": 2}, {"kind": "memory.embed", "timeoutSec": 600, "maxAttempts": 2}, {"kind": "memory.cleanup", "timeoutSec": 600, "maxAttempts": 2}, {"kind": "memory.levels", "timeoutSec": 300, "maxAttempts": 2}, {"kind": "memory.review", "timeoutSec": 600, "maxAttempts": 2}},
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

// Server owns the plugin HTTP routes and the shared database pool.
type Server struct {
	cfg   Config
	pool  *pgxpool.Pool
	store *MemoryStore
	comm  *CommStore
}

// NewServer builds the plugin server for the given configuration and database.
func NewServer(cfg Config, pool *pgxpool.Pool) *Server {
	return &Server{cfg: cfg, pool: pool, store: &MemoryStore{Pool: pool, CoreURL: cfg.CoreURL, Secret: cfg.Secret},
		comm: &CommStore{Pool: pool, CoreURL: cfg.CoreURL, Secret: cfg.Secret}}
}

// Handler mounts the plugin HTTP API: Manifest, MCP, jobs, lifecycle events and UI.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	r.Get("/plugin/manifest", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, s.cfg.Manifest()) })
	r.Group(func(r chi.Router) {
		r.Use(authenticate(s.cfg))
		r.Post("/mcp", func(w http.ResponseWriter, r *http.Request) { handleMCP(w, r, s.store, s.comm) })
		r.Get("/memories", handle(s.store.ListHTTP))
		r.Post("/memories", handle(s.store.AddHTTP))
		r.Patch("/memories/{id}", handle(s.store.UpdateHTTP))
		r.Delete("/memories/{id}", handle(s.store.DeleteHTTP))
		r.Delete("/memories", handle(s.store.ClearHTTP))
		r.Get("/comm/state", handle(s.comm.CommStateHTTP))
		r.Put("/comm/consent", handle(s.comm.ConsentHTTP))
		r.Delete("/comm", handle(s.comm.DeleteAllHTTP))
		r.Get("/comm/meetings", handle(s.comm.MeetingsHTTP))
		r.Post("/comm/meetings", handle(s.comm.MeetingsHTTP))
		r.Get("/comm/meetings/{id}", handle(s.comm.MeetingHTTP))
		r.Get("/comm/meetings/{id}/audio", handle(s.comm.MeetingAudioHTTP))
		r.Post("/comm/meetings/{id}/cancel", handle(s.comm.CancelMeetingHTTP))
		r.Post("/comm/meetings/{id}/retry", handle(s.comm.RetryMeetingHTTP))
		r.Post("/comm/meetings/{id}/commitments", handle(s.comm.ConfirmMeetingCommitmentsHTTP))
		r.Get("/channels", handle(s.comm.ChannelsHTTP))
		r.Get("/memory-tasks", handle(s.comm.TasksHTTP))
		r.Patch("/memory-tasks/{kind}", handle(s.comm.PatchTaskHTTP))
		r.Get("/memory-tasks/intervals", handle(s.store.GetIntervalsHTTP))
		r.Put("/memory-tasks/intervals", handle(s.store.PutIntervalsHTTP))
		r.Get("/settings/memory-collect", handle(s.store.GetIntervalsHTTP))
		r.Put("/settings/memory-collect", handle(s.store.PutIntervalsHTTP))
		r.Get("/comm/sources", handle(s.comm.AdminSourcesHTTP))
		r.Get("/comm/sources/{itemId}/muted-groups", handle(s.comm.MutedGroupsHTTP))
		r.Patch("/comm/sources/{id}", handle(s.comm.PatchAdminSourceHTTP))
		r.Get("/comm/usage", handle(s.comm.UsageHTTP))
		r.Get("/comm/usage/daily", handle(s.comm.UsageDailyHTTP))
		r.Get("/comm/people", handle(s.comm.TagsHTTP("person")))
		r.Post("/comm/people", handle(s.comm.CreatePersonHTTP))
		r.Get("/people", handle(s.comm.PeopleHTTP))
		r.Get("/people/{id}", handle(s.comm.PersonHTTP))
		r.Patch("/people/{id}", handle(s.comm.PatchPersonHTTP))
		r.Post("/people/{id}/merge", handle(s.comm.MergePersonHTTP))
		r.Post("/people/{id}/review/refresh", handle(s.comm.ReviewRefreshHTTP))
		r.Post("/commitments/complete/preview", handle(s.comm.CommitmentsCompletePreviewHTTP))
		r.Post("/commitments/complete", handle(s.comm.CommitmentsCompleteHTTP))
		r.Get("/comm/topics", handle(s.comm.TagsHTTP("topic")))
		r.Patch("/comm/topics/{id}", handle(s.comm.RenameTopicHTTP))
		r.Post("/comm/topics/{id}/merge", handle(s.comm.MergeTopicHTTP))
		r.Delete("/comm/topics/{id}", handle(s.comm.DeleteTopicHTTP))
		r.Get("/comm/graph", handle(s.comm.GraphHTTP))
		r.Get("/settings/comm", handle(s.store.GetSettingsHTTP))
		r.Patch("/settings/comm", handle(s.store.PatchSettingsHTTP))
		r.Get("/comm/notes", handle(s.comm.ListNotesHTTP))
		r.Get("/comm/notes/{id}", handle(s.comm.GetNoteHTTP))
		r.Patch("/comm/notes/{id}", handle(s.comm.PatchNoteHTTP))
		r.Delete("/comm/notes/{id}", handle(s.comm.DeleteNoteHTTP))
		r.Get("/commitments", handle(s.comm.ListCommitmentsHTTP))
		r.Patch("/commitments/{id}", handle(s.comm.PatchCommitmentHTTP))
		r.Post("/internal/v1/events", handle(s.EventsHTTP))
		r.Post("/internal/v1/jobs/{kind}", handle(s.JobHTTP))
		r.Get("/internal/v1/service-agent-runs/{name}", handle(s.ServiceAgentRunsHTTP))
		r.Get("/internal/v1/service-agent-stats/{name}", handle(s.ServiceAgentStatsHTTP))
	})
	r.Get("/state", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, map[string]any{"available": true}) })
	if st, err := os.Stat(s.cfg.WebDir); err == nil && st.IsDir() {
		files := http.StripPrefix("/plugins/memory/ui/", http.FileServer(http.Dir(s.cfg.WebDir)))
		r.Handle("/plugins/memory/ui/*", files)
	}
	return r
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
	server := NewServer(cfg, pool)
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			server.reconcileCollectIntervals(ctx)
			server.reconcileSystemJobs(ctx)
			server.reconcileTaskJobs(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	srv := &http.Server{Addr: cfg.Addr, Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second}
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

func hasScope(ctx context.Context, scope string) bool {
	c := claimsFrom(ctx)
	if c == nil {
		return false
	}
	for _, s := range c.Scope {
		if s == scope {
			return true
		}
	}
	return false
}

func handle(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			status := http.StatusBadRequest
			code := "invalid_request"
			if e, ok := err.(interface{ StatusCode() int }); ok {
				status = e.StatusCode()
			}
			if e, ok := err.(interface{ ErrorCode() string }); ok {
				code = e.ErrorCode()
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": err.Error()}})
		}
	}
}

// handleMCP serves the memory_save, memory_search and memory_delete tools.
func handleMCP(w http.ResponseWriter, r *http.Request, store *MemoryStore, comm *CommStore) {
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
		tools := []map[string]any{
			{"name": "memory_save", "description": "Save a durable fact or preference of the user to long-term memory.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}, "pinned": map[string]any{"type": "boolean"}}, "required": []string{"text"}}},
			{"name": "memory_search", "description": "Full-text search of the user's saved facts and preferences; all query words are required, word forms are matched.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string", "minLength": 1, "maxLength": 500}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "default": 10}, "offset": map[string]any{"type": "integer", "minimum": 0, "maximum": 10000, "default": 0}}, "required": []string{"query"}}},
			{"name": "memory_delete", "description": "Delete a record of the user's memory by id.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}, "required": []string{"id"}}},
		}
		if comm != nil && comm.Consented(r.Context(), uid) {
			tools = append(tools, commToolDefs()...)
			if hasScope(r.Context(), "service") {
				commitments := comm.CollectCommitmentsEnabled(r.Context(), uid)
				for _, def := range collectorToolDefs() {
					name, _ := def["name"].(string)
					if !commitments && (name == "commitment_save" || name == "commitment_close") {
						continue
					}
					tools = append(tools, def)
				}
			}
		}
		result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		var text string
		var isErr bool
		blockedCollectorTool := hasScope(r.Context(), "service") && (p.Name == "commitment_save" || p.Name == "commitment_close") &&
			comm != nil && !comm.CollectCommitmentsEnabled(r.Context(), uid)
		switch {
		case blockedCollectorTool:
			text, isErr = "unknown tool "+p.Name, true
		case isCommTool(p.Name):
			if comm == nil {
				text, isErr = "the communications memory is unavailable", true
			} else {
				text, isErr = comm.MCPCall(r.Context(), uid, p.Name, p.Arguments)
			}
		default:
			text, isErr = store.MCPCall(r.Context(), uid, p.Name, p.Arguments)
		}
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
