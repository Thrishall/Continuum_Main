package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"continuum/internal/api"
	"continuum/internal/channel"
	"continuum/internal/config"
	"continuum/internal/engine"
)

func main() {
	check := flag.Bool("healthcheck", false, "call /healthz and exit")
	flag.Parse()
	if *check {
		c := http.Client{Timeout: 3 * time.Second}
		r, err := c.Get("http://127.0.0.1:8080/healthz")
		if err != nil || r.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// Demo only: make throwaway tokens and print them to the terminal.
	if cfg.AdminToken == "" && cfg.OperatorToken == "" && cfg.ViewerToken == "" {
		cfg.ViewerToken, cfg.OperatorToken, cfg.AdminToken = rand.Text(), rand.Text(), rand.Text()
		fmt.Fprintf(os.Stderr, "\nDemo tokens (new on each start)\n  viewer   %s\n  operator %s\n  admin    %s\n\n",
			cfg.ViewerToken, cfg.OperatorToken, cfg.AdminToken)
	}
	var mock channel.Mock
	if cfg.Demo {
		mock.FailEvery = 7
	}
	e, err := engine.Load(cfg.SeedFile, cfg.StateFile, &mock, engine.Options{Demo: cfg.Demo})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.Interval > 0 {
		go schedule(ctx, e, cfg.Interval)
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.New(e, api.Tokens{Viewer: cfg.ViewerToken, Operator: cfg.OperatorToken, Admin: cfg.AdminToken}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	slog.Info("listening", "addr", cfg.Addr, "demo", cfg.Demo, "schedule", cfg.Interval.String())
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func schedule(ctx context.Context, e *engine.Engine, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := e.Run(); err != nil {
			slog.Error("scheduled run failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
