// Package presence tracks whether a web client is visible and focused. It is
// used to decide when a background assistant reply should go to Telegram.
package presence

import (
	"sync"
	"time"
)

type client struct {
	visible bool
	last    time.Time
}

type Tracker struct {
	mu      sync.Mutex
	clients map[string]client
}

func New() *Tracker { return &Tracker{clients: map[string]client{}} }

func (t *Tracker) Touch(id string, visible bool) {
	if id == "" {
		id = "default"
	}
	t.mu.Lock()
	t.clients[id] = client{visible: visible, last: time.Now()}
	t.mu.Unlock()
}

func (t *Tracker) WebActive() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	active := false
	for id, c := range t.clients {
		if now.Sub(c.last) > 20*time.Second {
			delete(t.clients, id)
			continue
		}
		if c.visible {
			active = true
		}
	}
	return active
}
