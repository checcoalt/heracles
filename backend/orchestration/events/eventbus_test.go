package events

import "testing"

// pending returns the value waiting on ch, if any, and whether ch is still
// open; it never blocks, since Publish delivers synchronously.
func pending(ch <-chan Event) (e Event, received, open bool) {
	select {
	case e, ok := <-ch:
		return e, ok, ok
	default:
		return Event{}, false, true
	}
}

// TestEventBusFanOut checks every subscriber receives a published value.
func TestEventBusFanOut(t *testing.T) {
	b := NewEventBus[Event](4)
	ch1, un1 := b.Subscribe()
	ch2, un2 := b.Subscribe()
	defer un1()
	defer un2()

	b.Publish(Event{Message: "x"})

	for i, ch := range []<-chan Event{ch1, ch2} {
		if e, ok, _ := pending(ch); !ok || e.Message != "x" {
			t.Errorf("subscriber %d got %+v (received %v), want x", i+1, e, ok)
		}
	}
}

// TestEventBusDoesNotReplay checks a subscriber misses values published
// before it subscribed.
func TestEventBusDoesNotReplay(t *testing.T) {
	b := NewEventBus[Event](4)
	b.Publish(Event{Message: "early"})

	ch, un := b.Subscribe()
	defer un()

	if e, ok, open := pending(ch); ok || !open {
		t.Fatalf("got %+v (open %v), want an open, empty channel", e, open)
	}
}

// TestEventBusDropsNewestWhenFull checks a full subscriber keeps what it
// buffered and misses the later values, without blocking Publish.
func TestEventBusDropsNewestWhenFull(t *testing.T) {
	b := NewEventBus[Event](2)
	ch, un := b.Subscribe()
	defer un()

	for _, m := range []string{"a", "b", "c"} {
		b.Publish(Event{Message: m})
	}

	for _, want := range []string{"a", "b"} {
		if e, ok, _ := pending(ch); !ok || e.Message != want {
			t.Fatalf("got %+v (received %v), want %s", e, ok, want)
		}
	}
	if e, ok, _ := pending(ch); ok {
		t.Fatalf("got %+v, want c dropped", e)
	}
}

// TestEventBusNonPositiveBufferSizeBuffersOne checks a zero or negative
// size falls back to a one-value buffer.
func TestEventBusNonPositiveBufferSizeBuffersOne(t *testing.T) {
	for _, size := range []int{0, -1} {
		b := NewEventBus[Event](size)
		ch, un := b.Subscribe()

		b.Publish(Event{Message: "x"})
		b.Publish(Event{Message: "y"})

		if e, ok, _ := pending(ch); !ok || e.Message != "x" {
			t.Errorf("size %d: got %+v (received %v), want x", size, e, ok)
		}
		if e, ok, _ := pending(ch); ok {
			t.Errorf("size %d: got %+v, want y dropped", size, e)
		}
		un()
	}
}

// TestEventBusUnsubscribe checks unsubscribing closes the channel, stops
// delivery, and is idempotent.
func TestEventBusUnsubscribe(t *testing.T) {
	b := NewEventBus[Event](4)
	ch, un := b.Subscribe()
	other, unOther := b.Subscribe()
	defer unOther()

	un()
	un()
	b.Publish(Event{Message: "x"})

	if _, _, open := pending(ch); open {
		t.Error("unsubscribed channel is still open")
	}
	if e, ok, _ := pending(other); !ok || e.Message != "x" {
		t.Errorf("remaining subscriber got %+v (received %v), want x", e, ok)
	}
}

// TestEventBusClose checks Close closes every channel, makes Publish a
// no-op, hands later subscribers a closed channel, and is idempotent.
func TestEventBusClose(t *testing.T) {
	b := NewEventBus[Event](4)
	ch, un := b.Subscribe()

	b.Close()
	b.Close()
	un()
	b.Publish(Event{Message: "late"})
	late, unLate := b.Subscribe()
	unLate()

	for name, c := range map[string]<-chan Event{"existing": ch, "late": late} {
		if e, ok, open := pending(c); ok || open {
			t.Errorf("%s subscriber got %+v (open %v), want a closed channel", name, e, open)
		}
	}
}

// TestEventKindString checks every kind's wire name, and the fallback.
func TestEventKindString(t *testing.T) {
	for k, want := range map[EventKind]string{EventInfo: "info", EventWarning: "warning", EventError: "error", EventKind(9): "unknown"} {
		if got := k.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", k, got, want)
		}
	}
}
