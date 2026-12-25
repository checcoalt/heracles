package events

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// redacted is a slog.LogValuer that hides its secret.
type redacted struct{ secret string }

// LogValue returns a placeholder instead of the secret.
func (redacted) LogValue() slog.Value { return slog.StringValue("***") }

// failingHandler accepts every record and fails to write it.
type failingHandler struct{ slog.Handler }

// Enabled accepts every level.
func (failingHandler) Enabled(context.Context, slog.Level) bool { return true }

// Handle always fails.
func (failingHandler) Handle(context.Context, slog.Record) error { return errors.New("disk full") }

// newCapture returns an event logger over a text handler writing to out at
// level, and the events it publishes.
func newCapture(out io.Writer, level slog.Level) (*slog.Logger, *[]Event) {
	var published []Event
	base := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level}))
	logger := NewEventLogger(base, func(e Event) error { published = append(published, e); return nil })
	return logger, &published
}

// attrs builds the expected attribute list from key, value pairs.
func attrs(kv ...string) []Attr {
	var out []Attr
	for i := 0; i < len(kv); i += 2 {
		out = append(out, Attr{Key: kv[i], Value: kv[i+1]})
	}
	return out
}

// TestEventLoggerPublishedEvent checks the level, component, message
// and attributes published for each shape of record.
func TestEventLoggerPublishedEvent(t *testing.T) {
	cases := []struct {
		name string
		log  func(l *slog.Logger)
		want Event
	}{
		{"record attrs stay apart from the message", func(l *slog.Logger) { l.Info("deploying node", "node", "plc1") },
			Event{Level: slog.LevelInfo, Message: "deploying node", Attrs: attrs("node", "plc1")}},
		{"message alone", func(l *slog.Logger) { l.Info("running") },
			Event{Level: slog.LevelInfo, Message: "running"}},
		{"warn level publishes a warning", func(l *slog.Logger) { l.Warn("slow") },
			Event{Level: slog.LevelWarn, Message: "slow"}},
		{"error level publishes an error", func(l *slog.Logger) { l.Error("deploy failed", "error", errors.New("boom")) },
			Event{Level: slog.LevelError, Message: "deploy failed", Attrs: attrs("error", "boom")}},
		{"bound attrs precede record attrs without scenario_id", func(l *slog.Logger) {
			l.With("scenario_id", "demo", "node", "plc1").Info("container started", "action", "up")
		}, Event{Level: slog.LevelInfo, Message: "container started", Attrs: attrs("node", "plc1", "action", "up")}},
		{"record scenario_id is left out", func(l *slog.Logger) { l.Info("m", "scenario_id", "demo", "k", 1) },
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("k", "1")}},
		{"a bound component is the event's component", func(l *slog.Logger) { l.With("component", "orchestration").Info("m", "k", 1) },
			Event{Level: slog.LevelInfo, Component: "orchestration", Message: "m", Attrs: attrs("k", "1")}},
		{"the first bound component stays, a later one is an attribute", func(l *slog.Logger) {
			l.With("component", "orchestration").With("component", "domain/deployment").Info("m")
		}, Event{Level: slog.LevelInfo, Component: "orchestration", Message: "m", Attrs: attrs("component", "domain/deployment")}},
		{"a component bound inside a group attr counts", func(l *slog.Logger) {
			l.With(slog.Group("", "component", "orchestration")).Info("m")
		}, Event{Level: slog.LevelInfo, Component: "orchestration", Message: "m"}},
		{"a record component wins over the bound one", func(l *slog.Logger) {
			l.With("component", "orchestration").Info("m", "component", "adapters/docker")
		}, Event{Level: slog.LevelInfo, Component: "adapters/docker", Message: "m"}},
		{"a component inside a group is an ordinary attribute", func(l *slog.Logger) { l.WithGroup("g").Info("m", "component", "x") },
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("g.component", "x")}},
		{"group qualifies bound and record keys", func(l *slog.Logger) {
			l.WithGroup("req").With("id", 1).Info("handled", "status", 200)
		}, Event{Level: slog.LevelInfo, Message: "handled", Attrs: attrs("req.id", "1", "req.status", "200")}},
		{"nested groups chain their names", func(l *slog.Logger) { l.WithGroup("a").WithGroup("b").Info("m", "k", 1) },
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("a.b.k", "1")}},
		{"bound attrs keep the group they were bound under", func(l *slog.Logger) {
			l.With("x", 1).WithGroup("g").Info("m", "y", 2)
		}, Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("x", "1", "g.y", "2")}},
		{"group attr is flattened", func(l *slog.Logger) { l.Info("m", slog.Group("req", "id", 1, "path", "/")) },
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("req.id", "1", "req.path", "/")}},
		{"group attr without a key is inlined", func(l *slog.Logger) { l.Info("m", slog.Group("", "k", 1)) },
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("k", "1")}},
		{"bound group attr is flattened", func(l *slog.Logger) { l.With(slog.Group("node", "name", "plc1")).Info("m") },
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("node.name", "plc1")}},
		{"log valuer is resolved", func(l *slog.Logger) { l.Info("m", "token", redacted{"hunter2"}) },
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("token", "***")}},
		{"bound log valuer is resolved", func(l *slog.Logger) { l.With("token", redacted{"hunter2"}).Info("m") },
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("token", "***")}},
		{"empty attr is dropped", func(l *slog.Logger) { l.Info("m", slog.Attr{}, "k", 1) }, //nolint:sloglint // mixing an empty Attr with pairs is the case under test
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("k", "1")}},
		{"duration renders as text", func(l *slog.Logger) { l.Info("m", "after", 2*time.Second) },
			Event{Level: slog.LevelInfo, Message: "m", Attrs: attrs("after", "2s")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logger, published := newCapture(io.Discard, slog.Level(-8))
			c.log(logger)
			if len(*published) != 1 {
				t.Fatalf("published %d events, want 1", len(*published))
			}
			got := (*published)[0]
			if got.Time.IsZero() {
				t.Error("event has no time")
			}
			got.Time = time.Time{}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("published %+v, want %+v", got, c.want)
			}
		})
	}
}

// TestEventLoggerDelegatesToBase checks the wrapped handler still writes the
// record with its bound and grouped attributes, component included.
func TestEventLoggerDelegatesToBase(t *testing.T) {
	var out bytes.Buffer
	logger, _ := newCapture(&out, slog.LevelInfo)

	logger.With("scenario_id", "demo", "component", "orchestration").WithGroup("req").Info("handled", "status", 200)

	got := out.String()
	for _, want := range []string{"msg=handled", "scenario_id=demo", "component=orchestration", "req.status=200"} {
		if !strings.Contains(got, want) {
			t.Errorf("base output %q lacks %q", got, want)
		}
	}
}

// TestEventLoggerLevels checks INFO and above is published whatever the base
// takes, and that the base gets only the records of its own level.
func TestEventLoggerLevels(t *testing.T) {
	for base, want := range map[slog.Level]struct{ published, logged int }{
		slog.LevelDebug: {published: 1, logged: 2},
		slog.LevelWarn:  {published: 1, logged: 0},
	} {
		var out bytes.Buffer
		logger, published := newCapture(&out, base)
		logger.Debug("detail")
		logger.Info("progress")
		if len(*published) != want.published || strings.Count(out.String(), "\n") != want.logged {
			t.Errorf("base at %v: published %+v and logged %q, want %+v lines", base, *published, out.String(), want)
		}
	}
}

// TestEventHandlerHandleReturnsBothErrors checks a failure to publish does not
// keep the record from the wrapped handler, and that both failures are returned.
func TestEventHandlerHandleReturnsBothErrors(t *testing.T) {
	base := slog.New(failingHandler{slog.DiscardHandler})
	handler := NewEventLogger(base, func(Event) error { return errors.New("log closed") }).Handler()

	err := handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "m", 0))

	if err == nil || err.Error() != "log closed\ndisk full" {
		t.Fatalf("Handle error = %v, want both failures", err)
	}
}

// TestEventHandlerEmptyGroupReturnsSameHandler checks WithGroup("") is the
// identity, as slog requires.
func TestEventHandlerEmptyGroupReturnsSameHandler(t *testing.T) {
	handler := NewEventLogger(slog.New(slog.DiscardHandler), func(Event) error { return nil }).Handler()
	if got := handler.WithGroup(""); got != handler {
		t.Fatalf("WithGroup(\"\") = %p, want the same handler %p", got, handler)
	}
}

// TestEventsAreValidUTF8 checks text that is not UTF-8, such as a program's output,
// becomes an event the wire can carry.
func TestEventsAreValidUTF8(t *testing.T) {
	var got []Event
	logger := NewEventLogger(slog.New(slog.DiscardHandler), func(e Event) error {
		got = append(got, e)
		return nil
	})
	logger.With("bound", "\xe9").Info("caf\xe9 ready", "output", "na\xefve")
	want := []Attr{{"bound", "\uFFFD"}, {"output", "na\uFFFDve"}}
	if len(got) != 1 || got[0].Message != "caf\uFFFD ready" || !slices.Equal(got[0].Attrs, want) {
		t.Fatalf("events = %q, want the invalid bytes replaced", got)
	}
}
