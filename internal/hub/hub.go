// Package hub fans changes out to WebSocket clients and to long-polling waiters.
package hub

import (
	"sync"

	"claudio/internal/model"
)

// Hub is safe for concurrent use.
type Hub struct {
	mu      sync.Mutex
	changed chan struct{}
	subs    map[chan model.Event]struct{}
}

// New returns an empty hub.
func New() *Hub {
	return &Hub{changed: make(chan struct{}), subs: map[chan model.Event]struct{}{}}
}

// Changed returns a channel that is closed at the next Publish. Take it before reading
// state, then wait on it, so no change is missed in between.
func (h *Hub) Changed() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.changed
}

// Publish wakes every waiter and sends e to every subscriber. A subscriber whose buffer is
// full is dropped (its channel closed); the app refetches everything when it reconnects.
func (h *Hub) Publish(e model.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.changed)
	h.changed = make(chan struct{})
	for c := range h.subs {
		select {
		case c <- e:
		default:
			delete(h.subs, c)
			close(c)
		}
	}
}

// Subscribe returns a channel of events and a function that ends the subscription.
func (h *Hub) Subscribe() (<-chan model.Event, func()) {
	c := make(chan model.Event, 64)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[c]; ok {
			delete(h.subs, c)
			close(c)
		}
	}
}
