// Package events provides a tiny in-process publish/subscribe broker used for
// Server-Sent Events streaming to the Web UI.
package events

import "sync"

// Event is a single message sent to SSE subscribers.
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// Broker fans out events to all subscribers without blocking publishers.
type Broker struct {
	mu   sync.RWMutex
	subs map[chan Event]struct{}
}

// New creates an empty broker.
func New() *Broker {
	return &Broker{subs: make(map[chan Event]struct{})}
}

// Subscribe returns a channel receiving events and an unsubscribe function.
// The channel is closed by the unsubscribe function.
func (b *Broker) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, ch)
			close(ch)
			b.mu.Unlock()
		})
	}
	return ch, cancel
}

// Publish sends an event to every subscriber. Slow subscribers are skipped
// instead of blocking the caller.
func (b *Broker) Publish(typ string, data any) {
	ev := Event{Type: typ, Data: data}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// HasSubscribers reports whether anyone is listening. Useful to skip expensive
// snapshot generation.
func (b *Broker) HasSubscribers() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs) > 0
}
