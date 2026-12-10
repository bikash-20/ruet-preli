// Command nightwatch serves the Night Watch real-time fraud detection API:
// GET /health and POST /decide.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"nightwatch/httpapi"
	"nightwatch/rules"
)

func main() {
	logOpts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if strings.EqualFold(os.Getenv("LOG_FORMAT"), "json") {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, logOpts)))
	} else {
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, logOpts)))
	}

	cfg := rules.ConfigFromEnv()
	compiler := rules.NewCompiler(cfg)
	srv := httpapi.NewServer(compiler)
	defer srv.Close()

	addr := os.Getenv("PORT")
	if addr == "" {
		addr = "8080"
	}

	httpSrv := &http.Server{
		Addr:              ":" + addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		slog.Info("nightwatch listening",
			"addr", httpSrv.Addr,
			"compiler_mode", cfg.Mode,
			"llm_fallback_chain", compiler.Providers(),
		)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server stopped", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	slog.Info("shutting down gracefully")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		slog.Error("shutdown error", "err", err)
	}
}
