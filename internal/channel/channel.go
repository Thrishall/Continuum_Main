// Package channel sends messages. Only a mock exists: nothing leaves the machine.
package channel

import (
	"errors"
	"sync"
)

// Sender delivers one message. A real provider must treat key as an
// idempotency key, because a send can be repeated after a crash.
type Sender interface {
	Send(key, phone, text string) error
}

// Mock fails every FailEvery-th new attempt so retries can be seen.
type Mock struct {
	FailEvery int
	mu        sync.Mutex
	count     int
	done      map[string]bool
}

func (m *Mock) Send(key, _, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done[key] {
		return nil
	}
	m.count++
	if m.FailEvery > 0 && m.count%m.FailEvery == 0 {
		return errors.New("provider timeout")
	}
	if m.done == nil {
		m.done = map[string]bool{}
	}
	m.done[key] = true
	return nil
}
