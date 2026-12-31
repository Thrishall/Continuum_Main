// Package config reads settings from the environment.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	Addr, SeedFile, StateFile              string
	ViewerToken, OperatorToken, AdminToken string
	Demo                                   bool
	Interval                               time.Duration // scheduler; 0 turns it off
}

// Load listens on this machine only by default.
func Load() (Config, error) {
	c := Config{
		Addr:          env("ADDR", "127.0.0.1:8080"),
		SeedFile:      env("SEED_FILE", "data/mock.json"),
		StateFile:     env("STATE_FILE", "data/state.json"),
		ViewerToken:   os.Getenv("VIEWER_TOKEN"),
		OperatorToken: os.Getenv("OPERATOR_TOKEN"),
		AdminToken:    os.Getenv("ADMIN_TOKEN"),
	}
	var err error
	if c.Demo, err = strconv.ParseBool(env("DEMO", "true")); err != nil {
		return c, fmt.Errorf("DEMO must be true or false")
	}
	// In demo mode the clock is manual, so the scheduler is off unless asked for.
	def := "1m"
	if c.Demo {
		def = "0s"
	}
	if c.Interval, err = time.ParseDuration(env("SCHEDULE_EVERY", def)); err != nil {
		return c, fmt.Errorf("SCHEDULE_EVERY: %w", err)
	}
	if c.Interval < 0 {
		return c, fmt.Errorf("SCHEDULE_EVERY cannot be negative")
	}
	seen := map[string]bool{}
	for _, t := range []string{c.ViewerToken, c.OperatorToken, c.AdminToken} {
		if t != "" && (len(t) < 16 || seen[t]) {
			return c, fmt.Errorf("tokens must be different and at least 16 characters")
		}
		seen[t] = true
	}
	if !c.Demo && c.AdminToken == "" {
		return c, fmt.Errorf("ADMIN_TOKEN is required when DEMO=false")
	}
	return c, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
