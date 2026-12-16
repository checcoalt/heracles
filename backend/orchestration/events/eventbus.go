package events

import "sync"

// EventBus fans each published value out to every current subscriber; a
// subscriber whose buffer is full misses the value, so a slow one never
// blocks the publisher.
type EventBus[T any] struct {
	bufferSize int

	mu     sync.Mutex
	subs   map[chan T]struct{}
	closed bool
}

// defaultBufferSize replaces a non-positive bufferSize.
const defaultBufferSize = 1

// NewEventBus returns a bus whose subscribers each buffer bufferSize values
// (defaultBufferSize when not positive) before dropping.
func NewEventBus[T any](bufferSize int) *EventBus[T] {
	if bufferSize <= 0 {
		bufferSize = defaultBufferSize
	}
	return &EventBus[T]{bufferSize: bufferSize, subs: make(map[chan T]struct{})}
}

// Subscribe returns a channel of values and a function to stop receiving;
// on a closed bus the channel is already closed.
func (b *EventBus[T]) Subscribe() (<-chan T, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ch := make(chan T, b.bufferSize)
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
func (b *EventBus[T]) Publish(e T) {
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
func (b *EventBus[T]) Close() {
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
