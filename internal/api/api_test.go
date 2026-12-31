package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"continuum/internal/channel"
	"continuum/internal/domain"
	"continuum/internal/engine"
)

var tok = Tokens{Viewer: "viewer-token-000000", Operator: "operator-token-0000", Admin: "admin-token-0000000"}

func call(t *testing.T, base, method, path, token, body string) (int, map[string]any) {
	t.Helper()
	r, err := http.NewRequest(method, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// Integration: real HTTP server, real state file, restart in the middle.
func TestIntegration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	d := engine.Data{
		Accounts: []domain.Account{{ID: "A1"}},
		Loans:    []domain.Loan{{ID: "L1", AccountID: "A1", State: domain.EarlyDPD, EMIPaise: 1000, RemainingEMIs: 3}},
	}
	o := engine.Options{Demo: true}
	s := httptest.NewServer(New(engine.New(d, &channel.Mock{}, path, o), tok))
	paid := `{"id":"e1","type":"payment_received","loan_id":"L1"}`

	cases := []struct {
		name, method, path, token, body string
		want                            int
	}{
		{"health is open", "GET", "/healthz", "", "", 200},
		{"ready", "GET", "/readyz", "", "", 200},
		{"no token", "GET", "/state", "", "", 401},
		{"wrong token", "GET", "/state", "nope", "", 401},
		{"viewer reads", "GET", "/state", tok.Viewer, "", 200},
		{"viewer cannot write", "POST", "/events", tok.Viewer, paid, 403},
		{"operator cannot move clock", "POST", "/next-day", tok.Operator, "", 403},
		{"unknown field", "POST", "/events", tok.Operator, `{"id":"z","nope":1}`, 400},
		{"over payment", "POST", "/events", tok.Operator, `{"id":"y","type":"partial_payment","loan_id":"L1","amount_paise":5000}`, 400},
		{"unknown loan", "POST", "/events", tok.Operator, `{"id":"x","type":"emi_missed","loan_id":"X"}`, 404},
		{"accepted", "POST", "/events", tok.Operator, paid, 202},
		{"duplicate", "POST", "/events", tok.Operator, paid, 200},
		{"same id, new content", "POST", "/events", tok.Operator, `{"id":"e1","type":"emi_missed","loan_id":"L1"}`, 409},
		{"detail", "GET", "/loans/L1", tok.Viewer, "", 200},
		{"run", "POST", "/run", tok.Operator, "", 200},
		{"admin statements", "POST", "/statements", tok.Admin, "", 200},
		{"run one loan", "POST", "/loans/actions", tok.Operator, `{"action":"run","loan_ids":["L1"]}`, 200},
		{"nothing selected", "POST", "/loans/actions", tok.Admin, `{"action":"run","loan_ids":[]}`, 400},
		{"unknown action", "POST", "/loans/actions", tok.Admin, `{"action":"x","loan_ids":["L1"]}`, 400},
		{"unknown selected loan", "POST", "/loans/actions", tok.Admin, `{"action":"run","loan_ids":["X"]}`, 404},
		{"viewer cannot run", "POST", "/loans/actions", tok.Viewer, `{"action":"run","loan_ids":["L1"]}`, 403},
		{"operator cannot move one loan", "POST", "/loans/actions", tok.Operator, `{"action":"next_day","loan_ids":["L1"]}`, 403},
		{"operator cannot send a statement", "POST", "/loans/actions", tok.Operator, `{"action":"statement","loan_ids":["L1"]}`, 403},
		{"operator cannot add a rule", "POST", "/rules", tok.Operator, `{"name":"a","days_before":[5],"enabled":true}`, 403},
		{"admin adds a rule", "POST", "/rules", tok.Admin, `{"name":"a","days_before":[5],"loan_ids":["L1"],"enabled":true}`, 201},
		{"bad rule", "POST", "/rules", tok.Admin, `{"name":"a","days_before":[99],"enabled":true}`, 400},
		{"edit the default", "PUT", "/rules/default", tok.Admin, `{"name":"Default","days_before":[4],"enabled":true}`, 200},
		{"edit a missing rule", "PUT", "/rules/x", tok.Admin, `{"name":"a","days_before":[4],"enabled":true}`, 404},
		{"default cannot be deleted", "DELETE", "/rules/default", tok.Admin, "", 400},
		{"script is served", "GET", "/app.js", "", "", 200},
	}
	for _, c := range cases {
		if got, _ := call(t, s.URL, c.method, c.path, c.token, c.body); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	s.Close()

	e, err := engine.Load("unused", path, &channel.Mock{}, o)
	if err != nil {
		t.Fatal(err)
	}
	s = httptest.NewServer(New(e, tok))
	defer s.Close()
	if code, out := call(t, s.URL, "POST", "/events", tok.Operator, paid); code != 200 || out["status"] != "duplicate_ignored" {
		t.Fatal("duplicate not remembered after restart:", code, out)
	}
}
