// Package events defines the runtime events of a scenario, the bus that keeps
// them for whoever follows them, and the slog handler that publishes log records
// as events.
package events

import (
	"log/slog"
	"time"
)

// Event is one entry in what a scenario, or a build, tells while it runs: a log
// record of level INFO or above. Its JSON form is a line of a deploy log.
type Event struct {
	// Time is when the event occurred.
	Time time.Time `json:"time"`
	// Level is the event's severity.
	Level slog.Level `json:"level"`
	// Component is the layer that logged the event, empty when none is bound.
	Component string `json:"component,omitempty"`
	// Message is the human-readable description, without attributes.
	Message string `json:"message"`
	// Attrs are the record's attributes, bound ones first, without the
	// scenario and the component.
	Attrs []Attr `json:"attrs,omitempty"`
}

// Attr is one attribute of a logged event, its value rendered as text.
type Attr struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}
