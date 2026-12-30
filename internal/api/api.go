// Package api exposes the HTTP endpoints and the dashboard.
package api

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"continuum/internal/domain"
	"continuum/internal/engine"
	"continuum/internal/journey"
)

//go:embed index.html
var page []byte

type role int

const (
	none role = iota
	viewer
	operator
	admin
)

var roleNames = [...]string{"none", "viewer", "operator", "admin"}

type Tokens struct{ Viewer, Operator, Admin string }

func (t Tokens) role(r *http.Request) role {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || got == "" {
		return none
	}
	for want, ro := range map[string]role{t.Viewer: viewer, t.Operator: operator, t.Admin: admin} {
		if want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1 {
			return ro
		}
	}
	return none
}

type handler func(w http.ResponseWriter, r *http.Request, actor string)

func New(e *engine.Engine, tokens Tokens) http.Handler {
	mux := http.NewServeMux()
	need := func(min role, h handler) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			switch got := tokens.role(r); {
			case got == none:
				w.Header().Set("WWW-Authenticate", "Bearer")
				reply(w, http.StatusUnauthorized, msg("error", "sign in with a token"))
			case got < min:
				reply(w, http.StatusForbidden, msg("error", "your role cannot do this"))
			default:
				h(w, r, roleNames[got])
			}
		}
	}

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, msg("status", "ok"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if err := e.Healthy(); err != nil {
			slog.Error("not ready", "error", err)
			reply(w, http.StatusServiceUnavailable, msg("status", "cannot save state"))
			return
		}
		reply(w, http.StatusOK, msg("status", "ready"))
	})
	mux.HandleFunc("GET /state", need(viewer, func(w http.ResponseWriter, _ *http.Request, role string) {
		reply(w, http.StatusOK, struct {
			engine.View
			Role string `json:"role"`
		}{e.Snapshot(), role})
	}))
	mux.HandleFunc("GET /loans/{id}", need(viewer, func(w http.ResponseWriter, r *http.Request, _ string) {
		d, err := e.Detail(r.PathValue("id"))
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, http.StatusOK, d)
	}))
	mux.HandleFunc("GET /loans/{id}/statement", need(viewer, func(w http.ResponseWriter, r *http.Request, _ string) {
		s, err := e.Statement(r.PathValue("id"))
		if err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, s)
	}))
	mux.HandleFunc("POST /events", need(operator, func(w http.ResponseWriter, r *http.Request, actor string) {
		var ev domain.Event
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&ev); err != nil || dec.Decode(&struct{}{}) != io.EOF {
			reply(w, http.StatusBadRequest, msg("error", "body must be one JSON event with known fields"))
			return
		}
		state, err := e.Handle(ev, actor)
		switch {
		case errors.Is(err, engine.ErrDuplicate):
			reply(w, http.StatusOK, msg("status", "duplicate_ignored"))
		case err != nil:
			fail(w, err)
		default:
			reply(w, http.StatusAccepted, map[string]string{"status": "accepted", "state": string(state)})
		}
	}))
	act := func(path string, min role, fn func() error) {
		mux.HandleFunc("POST "+path, need(min, func(w http.ResponseWriter, _ *http.Request, _ string) {
			if err := fn(); err != nil {
				fail(w, err)
				return
			}
			reply(w, http.StatusOK, msg("status", "ok"))
		}))
	}
	act("/run", operator, e.Run)
	act("/next-day", admin, func() error { return e.Advance(24 * time.Hour) })
	act("/statements", admin, func() error { _, err := e.Statements(); return err })
	return wrap(mux)
}

type recorder struct {
	http.ResponseWriter
	code int
}

func (r *recorder) WriteHeader(c int) { r.code = c; r.ResponseWriter.WriteHeader(c) }

// wrap adds security headers, a request id and one log line. No bodies or tokens are logged.
func wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, id := time.Now(), rand.Text()[:12]
		hd := w.Header()
		hd.Set("X-Request-ID", id)
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Cache-Control", "no-store")
		hd.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		rec := &recorder{w, http.StatusOK}
		h.ServeHTTP(rec, r)
		slog.Info("request", "id", id, "method", r.Method, "path", r.URL.Path, "status", rec.code, "ms", time.Since(start).Milliseconds())
	})
}

func msg(k, v string) map[string]string { return map[string]string{k: v} }

func fail(w http.ResponseWriter, err error) {
	code, text := http.StatusInternalServerError, "internal error"
	switch {
	case errors.Is(err, engine.ErrUnknownLoan):
		code = http.StatusNotFound
	case errors.Is(err, journey.ErrInvalidTransition), errors.Is(err, engine.ErrConflict):
		code = http.StatusConflict
	case errors.Is(err, engine.ErrInvalid), errors.Is(err, journey.ErrBadAmount):
		code = http.StatusBadRequest
	case errors.Is(err, engine.ErrPersist):
		code, text = http.StatusServiceUnavailable, engine.ErrPersist.Error()
	}
	if code < 500 {
		text = err.Error()
	} else {
		slog.Error("request failed", "error", err)
	}
	reply(w, code, msg("error", text))
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
