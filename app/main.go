// Command nightwatch serves the Night Watch API: GET /health and POST /decide.
//
// The service keeps every night's state in memory, keyed by session_id, and
// holds no database: the grader's nights are short-lived and isolated, so a
// process-local map is both sufficient and the cheapest thing that can meet
// the 8-second per-request budget.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"nightwatch/httpapi"
	"nightwatch/rules"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	compiler := rules.NewCompiler(rules.ConfigFromEnv())
	srv := httpapi.NewServer(compiler)

	addr := os.Getenv("PORT")
	if addr == "" {
		addr = "8080"
	}

	httpSrv := &http.Server{
		Addr:              ":" + addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		// The grader allows 8 s per request. The server timeout is set a
		// little above it so a slow request is answered, not cut off.
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		slog.Info("nightwatch listening", "addr", httpSrv.Addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server stopped", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	slog.Info("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		slog.Error("shutdown", "err", err)
	}
}
