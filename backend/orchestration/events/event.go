// Package events defines the runtime events a scenario's lifecycle emits,
// the generic bus that fans them out, and the slog handler that publishes
// log records as events.
package events

import "time"

// EventKind classifies a runtime event by severity.
type EventKind int

const (
	// EventInfo is an informational lifecycle message.
	EventInfo EventKind = iota
	// EventWarning flags a recoverable problem.
	EventWarning
	// EventError flags an error, such as one that stops the scenario.
	EventError
)

// String renders an EventKind for logs and wire encoding.
func (k EventKind) String() string {
	switch k {
	case EventInfo:
		return "info"
	case EventWarning:
		return "warning"
	case EventError:
		return "error"
	default:
		return "unknown"
	}
}

// Event is one entry in a scenario's lifecycle or runtime stream.
type Event struct {
	// Kind is the event's severity.
	Kind EventKind
	// Scenario is the identifier of the scenario the event belongs to.
	Scenario string
	// Message is the human-readable description, without attributes.
	Message string
	// Time is when the event occurred.
	Time time.Time
	// Level is the name of the log level the event was logged at (TRACE,
	// DEBUG, INFO, WARN, ERROR); empty for an event no log record produced.
	Level string
	// Component is the layer that logged the event, empty when none is bound.
	Component string
	// Attrs are the record's attributes, bound ones first, without the
	// scenario and the component.
	Attrs []Attr
}

// Attr is one attribute of a logged event, its value rendered as text.
type Attr struct {
	Key   string
	Value string
}
