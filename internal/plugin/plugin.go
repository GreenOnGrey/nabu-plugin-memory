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
		CoreURL: strings.TrimRight(os.Getenv("NABU_CORE_URL"), "/")}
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
	r := chi.NewRouter()
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	r.Get("/plugin/manifest", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, cfg.Manifest()) })
	r.Post("/mcp", handleMCP)
	r.Post("/internal/v1/events", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true})
	})
	r.Post("/internal/v1/jobs/{kind}", func(w http.ResponseWriter, r *http.Request) {
		logs(r.Context()).Info("plugin job", "kind", chi.URLParam(r, "kind"))
		writeJSON(w, map[string]any{"result": "ok"})
	})
	r.Get("/state", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, map[string]any{"available": true}) })
	r.Route("/migrating", func(r chi.Router) {})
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

// handleMCP serves an empty tool list until the memory domain is moved from nabu-core.
func handleMCP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "parse error"}})
		return
	}
	result := any(nil)
	switch req.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}}, "serverInfo": map[string]any{"name": "nabu-plugin-memory", "version": "1.0.0"}}
	case "tools/list":
		result = map[string]any{"tools": []any{}}
	case "tools/call":
		result = map[string]any{"content": []map[string]string{{"type": "text", "text": "tool is not implemented yet"}}, "isError": true}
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
