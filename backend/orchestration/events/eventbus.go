package events

import "sync"

// EventBus fans each published event out to every current subscriber; a
// subscriber whose buffer is full misses the event, so a slow one never
// blocks the publisher.
type EventBus struct {
	bufferSize int

	mu     sync.Mutex
	subs   map[chan Event]struct{}
	closed bool
}

// defaultBufferSize replaces a non-positive bufferSize.
const defaultBufferSize = 1

// NewEventBus returns a bus whose subscribers each buffer bufferSize events
// (defaultBufferSize when not positive) before dropping.
func NewEventBus(bufferSize int) *EventBus {
	if bufferSize <= 0 {
		bufferSize = defaultBufferSize
	}
	return &EventBus{bufferSize: bufferSize, subs: make(map[chan Event]struct{})}
}

// Subscribe returns a channel of events and a function to stop receiving;
// on a closed bus the channel is already closed.
func (b *EventBus) Subscribe() (<-chan Event, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ch := make(chan Event, b.bufferSize)
	if b.closed {
		close(ch)
		return ch, func() {}
	}
	b.subs[ch] = struct{}{}

	unsubscribe := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
	}
	return ch, unsubscribe
}

// Publish delivers e to every subscriber with room in its buffer.
func (b *EventBus) Publish(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// Close ends the bus, closing every subscriber's channel.
func (b *EventBus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for ch := range b.subs {
		close(ch)
		delete(b.subs, ch)
	}
}
