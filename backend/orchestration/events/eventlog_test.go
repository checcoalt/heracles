package events

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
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

// Handle always fails.
func (failingHandler) Handle(context.Context, slog.Record) error { return errors.New("disk full") }

// newCapture returns an event logger over a text handler writing to out at
// level, and the events it publishes.
func newCapture(out io.Writer, level slog.Level) (*slog.Logger, *[]Event) {
	var published []Event
	base := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level}))
	logger := NewEventLogger(base, func(e Event) { published = append(published, e) })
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

// TestEventLoggerPublishedEvent checks the kind, level, component, message
// and attributes published for each shape of record.
func TestEventLoggerPublishedEvent(t *testing.T) {
	cases := []struct {
		name string
		log  func(l *slog.Logger)
		want Event
	}{
		{"record attrs stay apart from the message", func(l *slog.Logger) { l.Info("deploying node", "node", "plc1") },
			Event{Kind: EventInfo, Level: "INFO", Message: "deploying node", Attrs: attrs("node", "plc1")}},
		{"message alone", func(l *slog.Logger) { l.Info("running") },
			Event{Kind: EventInfo, Level: "INFO", Message: "running"}},
		{"debug publishes as info with its level", func(l *slog.Logger) { l.Debug("cache hit") },
			Event{Kind: EventInfo, Level: "DEBUG", Message: "cache hit"}},
		{"trace publishes as info with its level", func(l *slog.Logger) { l.Log(context.Background(), slog.Level(-8), "passed") },
			Event{Kind: EventInfo, Level: "TRACE", Message: "passed"}},
		{"warn level publishes a warning", func(l *slog.Logger) { l.Warn("slow") },
			Event{Kind: EventWarning, Level: "WARN", Message: "slow"}},
		{"error level publishes an error", func(l *slog.Logger) { l.Error("deploy failed", "error", errors.New("boom")) },
			Event{Kind: EventError, Level: "ERROR", Message: "deploy failed", Attrs: attrs("error", "boom")}},
		{"bound attrs precede record attrs without scenario_id", func(l *slog.Logger) {
			l.With("scenario_id", "demo", "node", "plc1").Info("container started", "action", "up")
		}, Event{Kind: EventInfo, Level: "INFO", Message: "container started", Attrs: attrs("node", "plc1", "action", "up")}},
		{"record scenario_id is left out", func(l *slog.Logger) { l.Info("m", "scenario_id", "demo", "k", 1) },
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("k", "1")}},
		{"a bound component is the event's component", func(l *slog.Logger) { l.With("component", "orchestration").Info("m", "k", 1) },
			Event{Kind: EventInfo, Level: "INFO", Component: "orchestration", Message: "m", Attrs: attrs("k", "1")}},
		{"the first bound component stays, a later one is an attribute", func(l *slog.Logger) {
			l.With("component", "orchestration").With("component", "domain/deployment").Info("m")
		}, Event{Kind: EventInfo, Level: "INFO", Component: "orchestration", Message: "m", Attrs: attrs("component", "domain/deployment")}},
		{"a component bound inside a group attr counts", func(l *slog.Logger) {
			l.With(slog.Group("", "component", "orchestration")).Info("m")
		}, Event{Kind: EventInfo, Level: "INFO", Component: "orchestration", Message: "m"}},
		{"a record component wins over the bound one", func(l *slog.Logger) {
			l.With("component", "orchestration").Info("m", "component", "adapters/docker")
		}, Event{Kind: EventInfo, Level: "INFO", Component: "adapters/docker", Message: "m"}},
		{"a component inside a group is an ordinary attribute", func(l *slog.Logger) { l.WithGroup("g").Info("m", "component", "x") },
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("g.component", "x")}},
		{"group qualifies bound and record keys", func(l *slog.Logger) {
			l.WithGroup("req").With("id", 1).Info("handled", "status", 200)
		}, Event{Kind: EventInfo, Level: "INFO", Message: "handled", Attrs: attrs("req.id", "1", "req.status", "200")}},
		{"nested groups chain their names", func(l *slog.Logger) { l.WithGroup("a").WithGroup("b").Info("m", "k", 1) },
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("a.b.k", "1")}},
		{"bound attrs keep the group they were bound under", func(l *slog.Logger) {
			l.With("x", 1).WithGroup("g").Info("m", "y", 2)
		}, Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("x", "1", "g.y", "2")}},
		{"group attr is flattened", func(l *slog.Logger) { l.Info("m", slog.Group("req", "id", 1, "path", "/")) },
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("req.id", "1", "req.path", "/")}},
		{"group attr without a key is inlined", func(l *slog.Logger) { l.Info("m", slog.Group("", "k", 1)) },
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("k", "1")}},
		{"bound group attr is flattened", func(l *slog.Logger) { l.With(slog.Group("node", "name", "plc1")).Info("m") },
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("node.name", "plc1")}},
		{"log valuer is resolved", func(l *slog.Logger) { l.Info("m", "token", redacted{"hunter2"}) },
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("token", "***")}},
		{"bound log valuer is resolved", func(l *slog.Logger) { l.With("token", redacted{"hunter2"}).Info("m") },
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("token", "***")}},
		{"empty attr is dropped", func(l *slog.Logger) { l.Info("m", slog.Attr{}, "k", 1) }, //nolint:sloglint // mixing an empty Attr with pairs is the case under test
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("k", "1")}},
		{"duration renders as text", func(l *slog.Logger) { l.Info("m", "after", 2*time.Second) },
			Event{Kind: EventInfo, Level: "INFO", Message: "m", Attrs: attrs("after", "2s")}},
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

// TestEventLoggerSkipsRecordsBelowBaseLevel checks a record the base handler
// rejects is neither published nor written.
func TestEventLoggerSkipsRecordsBelowBaseLevel(t *testing.T) {
	var out bytes.Buffer
	logger, published := newCapture(&out, slog.LevelWarn)

	logger.Info("ignored")

	if len(*published) != 0 || out.Len() != 0 {
		t.Fatalf("published %+v and wrote %q, want nothing", *published, out.String())
	}
}

// TestEventHandlerHandleReturnsBaseError checks the event is published even
// when the wrapped handler fails, and its error is returned.
func TestEventHandlerHandleReturnsBaseError(t *testing.T) {
	var messages []string
	base := slog.New(failingHandler{slog.DiscardHandler})
	handler := NewEventLogger(base, func(e Event) { messages = append(messages, e.Message) }).Handler()

	err := handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "m", 0))

	if err == nil || err.Error() != "disk full" {
		t.Fatalf("Handle error = %v, want disk full", err)
	}
	if len(messages) != 1 || messages[0] != "m" {
		t.Fatalf("published %q, want [m]", messages)
	}
}

// TestEventHandlerEmptyGroupReturnsSameHandler checks WithGroup("") is the
// identity, as slog requires.
func TestEventHandlerEmptyGroupReturnsSameHandler(t *testing.T) {
	handler := NewEventLogger(slog.New(slog.DiscardHandler), func(Event) {}).Handler()
	if got := handler.WithGroup(""); got != handler {
		t.Fatalf("WithGroup(\"\") = %p, want the same handler %p", got, handler)
	}
}

// TestKindFromLevel checks every level band maps to its kind, boundaries
// included.
func TestKindFromLevel(t *testing.T) {
	cases := []struct {
		name  string
		level slog.Level
		want  EventKind
	}{
		{"debug is info", slog.LevelDebug, EventInfo},
		{"info is info", slog.LevelInfo, EventInfo},
		{"just below warn is info", slog.LevelWarn - 1, EventInfo},
		{"warn is warning", slog.LevelWarn, EventWarning},
		{"just below error is warning", slog.LevelError - 1, EventWarning},
		{"error is error", slog.LevelError, EventError},
		{"above error is error", slog.LevelError + 4, EventError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := kindFromLevel(c.level); got != c.want {
				t.Fatalf("kindFromLevel(%v) = %v, want %v", c.level, got, c.want)
			}
		})
	}
}

// TestLevelName checks the published level names, TRACE below debug
// included.
func TestLevelName(t *testing.T) {
	cases := map[slog.Level]string{
		slog.Level(-8):  "TRACE",
		slog.Level(-5):  "TRACE",
		slog.LevelDebug: "DEBUG",
		slog.LevelInfo:  "INFO",
		slog.LevelWarn:  "WARN",
		slog.LevelError: "ERROR",
	}
	for level, want := range cases {
		if got := levelName(level); got != want {
			t.Errorf("levelName(%d) = %q, want %q", level, got, want)
		}
	}
}
