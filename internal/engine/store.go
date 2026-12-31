package engine

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"continuum/internal/channel"
	"continuum/internal/domain"
)

// Data is everything that is saved.
type Data struct {
	Accounts  []domain.Account  `json:"accounts"`
	Loans     []domain.Loan     `json:"loans"`
	Messages  []domain.Message  `json:"messages"`
	Decisions []domain.Decision `json:"decisions"`
	Audit     []domain.Audit    `json:"audit"`
	Events    map[string]string `json:"events"` // event id -> content hash
	Now       time.Time         `json:"now"`    // used by the demo clock only
	// Rules is nil only in seed files and in state saved before rules existed.
	Rules []domain.ReminderRule `json:"rules"`
}

func (d Data) clone() Data {
	d.Accounts = slices.Clone(d.Accounts)
	d.Loans = slices.Clone(d.Loans)
	d.Messages = slices.Clone(d.Messages)
	d.Decisions = slices.Clip(d.Decisions) // append-only
	d.Audit = slices.Clip(d.Audit)         // append-only
	d.Events = maps.Clone(d.Events)
	d.Rules = slices.Clone(d.Rules) // a rule is replaced whole, never changed in place
	return d
}

func (d Data) validate() error {
	if len(d.Loans) == 0 {
		return errors.New("invalid data: no loans")
	}
	accounts := map[string]bool{}
	for _, a := range d.Accounts {
		accounts[a.ID] = true
	}
	seen := map[string]bool{}
	for _, l := range d.Loans {
		if l.ID == "" || seen[l.ID] || !accounts[l.AccountID] || l.EMIPaise <= 0 {
			return errors.New("invalid data: loan " + l.ID)
		}
		seen[l.ID] = true
	}
	return nil
}

// write replaces the file atomically and flushes it to disk.
func write(path string, d Data) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op after a successful rename
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// Load prefers saved state and falls back to the seed file.
func Load(seed, state string, s channel.Sender, o Options) (*Engine, error) {
	b, err := os.ReadFile(state)
	if errors.Is(err, os.ErrNotExist) {
		b, err = os.ReadFile(seed)
	}
	if err != nil {
		return nil, err
	}
	var d Data
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	if err := d.validate(); err != nil {
		return nil, err
	}
	e := New(d, s, state, o)
	return e, e.Healthy()
}

// Healthy reports whether state can still be saved.
func (e *Engine) Healthy() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.path == "" {
		return nil
	}
	return write(e.path, e.d)
}
