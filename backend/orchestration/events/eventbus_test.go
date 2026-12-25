package events

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// logBuffer is a bus's log in memory: it counts its closes and fails its writes
// with err when set.
type logBuffer struct {
	bytes.Buffer
	closes int
	err    error
}

// Write appends p, or fails.
func (l *logBuffer) Write(p []byte) (int, error) {
	if l.err != nil {
		return 0, l.err
	}
	return l.Buffer.Write(p)
}

// Close counts a close.
func (l *logBuffer) Close() error {
	l.closes++
	return nil
}

// publish adds an event per message.
func publish(t *testing.T, b *EventBus, messages ...string) {
	t.Helper()
	for _, m := range messages {
		if err := b.Publish(Event{Message: m}); err != nil {
			t.Fatalf("Publish(%q) = %v", m, err)
		}
	}
}

// closeBus closes b.
func closeBus(t *testing.T, b *EventBus) {
	t.Helper()
	if err := b.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
}

// read returns the messages of stream until it closes.
func read(t *testing.T, stream <-chan Event) []string {
	t.Helper()
	var out []string
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-stream:
			if !ok {
				return out
			}
			out = append(out, e.Message)
		case <-deadline:
			t.Fatalf("the stream never closed after %q", out)
		}
	}
}

// TestFollowGivesEveryFollowerEveryEvent checks a follower that comes late gets
// the events from the first, one that starts at Len those that come next, and that
// both end with the bus.
func TestFollowGivesEveryFollowerEveryEvent(t *testing.T) {
	b := NewEventBus(nil)
	early := b.Follow(t.Context(), 0, nil)
	publish(t, b, "a", "b")
	late, next := b.Follow(t.Context(), 0, nil), b.Follow(t.Context(), b.Len(), nil)
	publish(t, b, "c")
	closeBus(t, b)
	for name, tc := range map[string]struct {
		stream <-chan Event
		want   []string
	}{
		"early": {early, []string{"a", "b", "c"}},
		"late":  {late, []string{"a", "b", "c"}},
		"next":  {next, []string{"c"}},
		"after": {b.Follow(t.Context(), 0, nil), []string{"a", "b", "c"}},
	} {
		if got := read(t, tc.stream); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s follower got %q, want %q", name, got, tc.want)
		}
	}
}

// TestFollowUntilLosesNothing checks everything published before until closed is
// delivered, however far behind the reader is, and that the stream then ends though
// the bus is open.
func TestFollowUntilLosesNothing(t *testing.T) {
	const events = 200
	for range 200 {
		b := NewEventBus(nil)
		until := make(chan struct{})
		stream := b.Follow(t.Context(), 0, until)
		go func() {
			for i := range events {
				_ = b.Publish(Event{Message: strconv.Itoa(i)})
			}
			close(until)
		}()
		got := read(t, stream)
		if len(got) != events || got[events-1] != strconv.Itoa(events-1) {
			t.Fatalf("read %d events, want all %d", len(got), events)
		}
	}
}

// TestFollowEndsWithItsContext checks an abandoned stream closes, whether it waits
// for an event or for its reader.
func TestFollowEndsWithItsContext(t *testing.T) {
	b := NewEventBus(nil)
	for _, published := range []int{0, 1} {
		ctx, cancel := context.WithCancel(t.Context())
		if published > 0 {
			publish(t, b, "unread")
		}
		stream := b.Follow(ctx, b.Len()-published, nil)
		cancel()
		read(t, stream)
	}
}

// TestEventBusLog checks the log holds the events as ReadLog gives them back,
// that it is closed once with the bus, and that nothing is added afterwards.
func TestEventBusLog(t *testing.T) {
	log := &logBuffer{}
	b := NewEventBus(log)
	want := []Event{
		{Time: time.Date(2026, 12, 25, 10, 0, 0, 5000, time.UTC), Level: slog.LevelInfo, Component: "orchestration", Message: "node \"plc\" started"},
		{Time: time.Date(2026, 12, 25, 10, 0, 1, 0, time.UTC), Level: slog.LevelError, Message: "two\nlines", Attrs: []Attr{{Key: "k", Value: "v"}}},
	}
	for _, e := range want {
		if err := b.Publish(e); err != nil {
			t.Fatalf("Publish = %v", err)
		}
	}
	closeBus(t, b)
	closeBus(t, b)
	publish(t, b, "late")
	if n := strings.Count(log.String(), "\n"); n != len(want) || log.closes != 1 || b.Len() != len(want) {
		t.Fatalf("log = %q, closed %d times, %d events; want one line per event and one close", log.String(), log.closes, b.Len())
	}
	if got, err := ReadLog(&log.Buffer); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadLog = %+v, %v; want %+v", got, err, want)
	}
}

// TestEventBusLogFailure checks an event the log cannot take still reaches the
// followers, and that Publish says so once, giving the log up.
func TestEventBusLogFailure(t *testing.T) {
	full := errors.New("disk full")
	b := NewEventBus(&logBuffer{err: full})
	if err := b.Publish(Event{Message: "a"}); !errors.Is(err, full) {
		t.Fatalf("Publish = %v, want the log's failure", err)
	}
	publish(t, b, "b")
	closeBus(t, b)
	if got := read(t, b.Follow(t.Context(), 0, nil)); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("followers got %q, want every event", got)
	}
}

// TestReadLog checks a line being written is left out, and one that is no event is
// an error naming it.
func TestReadLog(t *testing.T) {
	const line = `{"time":"2026-12-25T10:00:00Z","level":"WARN","message":"slow"}` + "\n"
	got, err := ReadLog(strings.NewReader(line + line[:20]))
	if err != nil || len(got) != 1 || got[0].Level != slog.LevelWarn || got[0].Message != "slow" {
		t.Errorf("ReadLog of a log being written = %+v, %v; want its whole lines", got, err)
	}
	if got, err := ReadLog(strings.NewReader("")); err != nil || got != nil {
		t.Errorf("ReadLog of an empty log = %+v, %v", got, err)
	}
	if _, err := ReadLog(strings.NewReader(line + "not json\n")); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("ReadLog of a corrupt log = %v, want the line named", err)
	}
}
