package events

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

// Attribute keys the event carries in fields of its own rather than in Attrs.
const (
	scenarioKey  = "scenario_id"
	componentKey = "component"
)

// eventHandler is a slog.Handler that publishes every record of level INFO or
// above as an Event, and passes to next the records next accepts.
type eventHandler struct {
	next    slog.Handler
	publish func(Event) error
	// bound are the WithAttrs attributes, flattened under their group.
	bound []Attr
	// component is the first component bound outside any group.
	component string
	// group is the dot-joined chain of WithGroup names, prefixed to keys.
	group string
}

// NewEventLogger returns a logger that logs through base and also publishes
// every record of level INFO or above, whatever level base takes, as an Event: the
// bare message, the level, the component and the other attributes.
func NewEventLogger(base *slog.Logger, publish func(Event) error) *slog.Logger {
	return slog.New(&eventHandler{next: base.Handler(), publish: publish})
}

// Enabled accepts what is published and what the wrapped handler accepts.
func (h *eventHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo || h.next.Enabled(ctx, level)
}

// Handle publishes r as an event and hands it to next, each if it takes its
// level, and returns the errors of both.
func (h *eventHandler) Handle(ctx context.Context, r slog.Record) error {
	var published, logged error
	if r.Level >= slog.LevelInfo {
		published = h.publish(h.event(r))
	}
	if h.next.Enabled(ctx, r.Level) {
		logged = h.next.Handle(ctx, r)
	}
	return errors.Join(published, logged)
}

// WithAttrs returns a handler that binds attrs, under the current group, on
// both the event and the wrapped handler. As in the console handler, the
// first component bound outside any group is the event's; a later one stays
// an ordinary attribute.
func (h *eventHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clone := *h
	clone.next = h.next.WithAttrs(attrs)
	clone.bound = slices.Clone(h.bound)
	for _, a := range attrs {
		clone.component = appendAttr(&clone.bound, h.group, a, clone.component, clone.component == "")
	}
	return &clone
}

// WithGroup returns a handler that qualifies later keys with name; an empty
// name returns h, as slog requires.
func (h *eventHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	clone := *h
	clone.next = h.next.WithGroup(name)
	clone.group = groupedKey(h.group, name)
	return &clone
}

// event returns r as an Event: its message, time and level, the component,
// and the bound attributes followed by the record's own.
func (h *eventHandler) event(r slog.Record) Event {
	attrs := slices.Clone(h.bound)
	component := h.component
	r.Attrs(func(a slog.Attr) bool {
		component = appendAttr(&attrs, h.group, a, component, true)
		return true
	})
	return Event{
		Message:   validText(r.Message),
		Time:      r.Time,
		Level:     r.Level,
		Component: component,
		Attrs:     attrs,
	}
}

// appendAttr adds a to attrs, its key qualified by group, following slog's
// rules: values are resolved, groups are flattened, empty attributes are
// dropped. The scenario attribute is left out; when take is set, a component
// outside any group is returned in place of component instead of being added.
func appendAttr(attrs *[]Attr, group string, a slog.Attr, component string, take bool) string {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return component
	}
	// A group's members are qualified by its key; a group without a key is inlined
	if a.Value.Kind() == slog.KindGroup {
		inner := group
		if a.Key != "" {
			inner = groupedKey(group, a.Key)
		}
		for _, member := range a.Value.Group() {
			component = appendAttr(attrs, inner, member, component, take)
		}
		return component
	}
	key := groupedKey(group, a.Key)
	switch {
	case key == scenarioKey:
		return component
	case key == componentKey && take:
		return a.Value.String()
	}
	*attrs = append(*attrs, Attr{Key: key, Value: validText(fmt.Sprint(a.Value.Any()))})
	return component
}

// validText replaces what is not UTF-8 in s, such as bytes of a program's output,
// which no stream of events could carry.
func validText(s string) string {
	return strings.ToValidUTF8(s, "\uFFFD")
}

// groupedKey prefixes key with the dot-joined group chain, as slog's text
// and JSON handlers do.
func groupedKey(group, key string) string {
	if group == "" {
		return key
	}
	return group + "." + key
}
