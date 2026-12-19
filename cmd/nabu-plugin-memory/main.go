// Command nabu-plugin-memory is the memory plugin of Nabu (FTR.NAB.MEM-0004).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/GreenOnGrey/nabu-plugin-memory/internal/plugin"
)

var version = "dev"

func main() {
	mode := "serve"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	if mode == "version" {
		fmt.Println(version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg := plugin.LoadConfig()
	if mode == "migrate" {
		if err := plugin.Migrate(ctx, cfg.DatabaseURL); err != nil {
			slog.Error("migrate", "err", err)
			os.Exit(1)
		}
		slog.Info("migrations applied")
		return
	}
	if mode != "serve" {
		fmt.Fprintln(os.Stderr, "usage: nabu-plugin-memory [serve|migrate|version]")
		os.Exit(2)
	}
	if err := plugin.Run(ctx, cfg); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("plugin stopped", "err", err)
		os.Exit(1)
	}
}
