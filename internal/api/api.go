// Package api exposes the HTTP endpoints and the dashboard.
package api

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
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

//go:embed web
var web embed.FS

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

	for path, file := range map[string]string{"/{$}": "web/index.html", "/app.css": "web/app.css", "/app.js": "web/app.js"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, web, file) })
	}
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
		if !decode(w, r, &ev) {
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
	run := func(w http.ResponseWriter, action string, ids []string, actor string) {
		res, err := e.Act(action, ids, actor)
		if err != nil {
			fail(w, err)
			return
		}
		sum := map[string]int{}
		for _, r := range res {
			sum[r.Outcome]++
		}
		reply(w, http.StatusOK, map[string]any{"status": "ok", "summary": sum, "results": res})
	}
	actions := map[string]role{engine.ActRun: operator, engine.ActNextDay: admin, engine.ActStatement: admin}
	for path, action := range map[string]string{"/run": engine.ActRun, "/next-day": engine.ActNextDay, "/statements": engine.ActStatement} {
		mux.HandleFunc("POST "+path, need(actions[action], func(w http.ResponseWriter, _ *http.Request, actor string) {
			run(w, action, nil, actor)
		}))
	}
	// One or more selected loans.
	mux.HandleFunc("POST /loans/actions", need(operator, func(w http.ResponseWriter, r *http.Request, actor string) {
		var in struct {
			Action  string   `json:"action"`
			LoanIDs []string `json:"loan_ids"`
		}
		if !decode(w, r, &in) {
			return
		}
		if min, ok := actions[in.Action]; ok && tokens.role(r) < min {
			reply(w, http.StatusForbidden, msg("error", "your role cannot do this"))
			return
		}
		if len(in.LoanIDs) == 0 { // never treat an empty selection as every loan
			reply(w, http.StatusBadRequest, msg("error", "select at least one loan"))
			return
		}
		run(w, in.Action, in.LoanIDs, actor)
	}))
	saveRule := func(code int) handler {
		return func(w http.ResponseWriter, r *http.Request, actor string) {
			var in struct {
				Name       string   `json:"name"`
				DaysBefore []int    `json:"days_before"`
				LoanIDs    []string `json:"loan_ids"`
				Enabled    bool     `json:"enabled"`
			}
			if !decode(w, r, &in) {
				return
			}
			rule, err := e.SaveRule(r.PathValue("id"), domain.ReminderRule{Name: in.Name, DaysBefore: in.DaysBefore, LoanIDs: in.LoanIDs, Enabled: in.Enabled}, actor)
			if err != nil {
				fail(w, err)
				return
			}
			reply(w, code, rule)
		}
	}
	mux.HandleFunc("POST /rules", need(admin, saveRule(http.StatusCreated)))
	mux.HandleFunc("PUT /rules/{id}", need(admin, saveRule(http.StatusOK)))
	mux.HandleFunc("DELETE /rules/{id}", need(admin, func(w http.ResponseWriter, r *http.Request, actor string) {
		if err := e.DeleteRule(r.PathValue("id"), actor); err != nil {
			fail(w, err)
			return
		}
		reply(w, http.StatusOK, msg("status", "deleted"))
	}))
	return wrap(mux)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || dec.Decode(&struct{}{}) != io.EOF {
		reply(w, http.StatusBadRequest, msg("error", "body must be one JSON object with known fields"))
		return false
	}
	return true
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
		hd.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		rec := &recorder{w, http.StatusOK}
		h.ServeHTTP(rec, r)
		slog.Info("request", "id", id, "method", r.Method, "path", r.URL.Path, "status", rec.code, "ms", time.Since(start).Milliseconds())
	})
}

func msg(k, v string) map[string]string { return map[string]string{k: v} }

func fail(w http.ResponseWriter, err error) {
	code, text := http.StatusInternalServerError, "internal error"
	switch {
	case errors.Is(err, engine.ErrUnknownLoan), errors.Is(err, engine.ErrUnknownRule):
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
