package events

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// EventBus keeps the events of one deploy, or one build, in order, for any number
// of followers. None of them ever misses one, however slow it is, and one that
// comes late reads them all from the first; the publisher waits for nobody.
type EventBus struct {
	mu sync.Mutex
	// log takes every event as a line of JSON; nil keeps them in memory alone.
	log    io.WriteCloser
	events []Event
	closed bool
	// changed closes, and is replaced, at each new event and when the bus closes.
	changed chan struct{}
}

// NewEventBus returns an empty bus that also writes its events to log, which it
// closes with itself; a nil log writes none.
func NewEventBus(log io.WriteCloser) *EventBus {
	return &EventBus{log: log, changed: make(chan struct{})}
}

// Publish adds e, unless the bus is closed. When the log cannot take it, it returns
// the failure and gives the log up: the followers go on getting every event.
func (b *EventBus) Publish(e Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.events = append(b.events, e)
	b.wake()
	if b.log == nil {
		return nil
	}
	line, err := json.Marshal(e)
	if err == nil {
		_, err = b.log.Write(append(line, '\n'))
	}
	if err != nil {
		err = errors.Join(fmt.Errorf("log event: %w", err), b.log.Close())
		b.log = nil
	}
	return err
}

// Close ends the bus and its log: every follower ends once it has read what is
// there. A second call does nothing.
func (b *EventBus) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	b.wake()
	if b.log == nil {
		return nil
	}
	return b.log.Close()
}

// wake tells every follower to look again; b.mu is held.
func (b *EventBus) wake() {
	close(b.changed)
	b.changed = make(chan struct{})
}

// Len returns how many events there are: following from it gives the ones that
// come next.
func (b *EventBus) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.events)
}

// Follow streams the events from index from on, those already there and those
// that come, until the bus closes, until closes or ctx ends. Every event published
// before until closed is still delivered; a nil until never closes.
func (b *EventBus) Follow(ctx context.Context, from int, until <-chan struct{}) <-chan Event {
	out := make(chan Event)
	go func() {
		defer close(out)
		last := false
		for {
			events, ended, changed := b.since(from)
			for _, e := range events {
				select {
				case out <- e:
				case <-ctx.Done():
					return
				}
			}
			from += len(events)
			if ended || last {
				return
			}
			select {
			case <-changed:
			case <-until:
				last = true
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// since returns the events from index from on, whether they are the last ones,
// and the channel that closes when that changes.
func (b *EventBus) since(from int) (events []Event, ended bool, changed <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.events[from:len(b.events):len(b.events)], b.closed, b.changed
}

// ReadLog returns the events of a bus's log. A last line still without its end is
// being written, or was cut short, and is left out.
func ReadLog(r io.Reader) ([]Event, error) {
	var out []Event
	lines := bufio.NewReader(r)
	for {
		line, err := lines.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		var e Event
		if err == nil {
			err = json.Unmarshal(line, &e)
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", len(out)+1, err)
		}
		out = append(out, e)
	}
}
