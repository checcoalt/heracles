package schema

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// BindMode is what a node may do with a file or folder a bind gives it.
type BindMode string

const (
	// BindReadOnly mounts the source read-only, the default when an entry names no
	// mode.
	BindReadOnly BindMode = "ro"
	// BindCopy gives the node its own copy of a scenario file, made before it starts:
	// the node may change it, a restart keeps the change, and each deploy makes it
	// again from the scenario's file.
	BindCopy BindMode = "copy"
	// BindReadWrite mounts a host folder the node writes in place.
	BindReadWrite BindMode = "rw"
)

// Bind is a file or folder a node gets, written "source:containerPath[:mode]".
type Bind struct {
	// Source is a file of the scenario, relative to its src/, or an absolute path on
	// the host.
	Source string
	// Path is the clean absolute path inside the container.
	Path string
	Mode BindMode
}

// FromHost reports whether b's source is a path on the host, not a scenario file.
func (b Bind) FromHost() bool {
	return path.IsAbs(b.Source)
}

// receives reports whether making the copy of other would write into b, a host folder.
func (b Bind) receives(other Bind) bool {
	return b.FromHost() && other.Mode == BindCopy && strings.HasPrefix(other.Path, b.Path+"/")
}

// String returns the entry ParseBinds reads back as b, without the mode when it is
// the default.
func (b Bind) String() string {
	entry := b.Source + ":" + b.Path
	if b.Mode != BindReadOnly {
		entry += ":" + string(b.Mode)
	}
	return entry
}

// ParseBinds parses entries in order, failing on the first malformed one, on two with
// the same container path, or on a copy inside a host folder; nil for none.
func ParseBinds(entries []string) ([]Bind, error) {
	var out []Bind
	for _, entry := range entries {
		b, err := parseBind(entry)
		if err != nil {
			return nil, err
		}
		for _, other := range out {
			if other.Path == b.Path || other.receives(b) || b.receives(other) {
				return nil, fmt.Errorf("bind %q: container path %q is taken by bind %q", entry, b.Path, other)
			}
		}
		out = append(out, b)
	}
	return out, nil
}

// BindEntries renders binds as their entries; nil for none.
func BindEntries(binds []Bind) []string {
	var out []string
	for _, b := range binds {
		out = append(out, b.String())
	}
	return out
}

// parseBind parses one "source:containerPath[:mode]" entry, checking both paths and
// that the source allows the mode.
func parseBind(entry string) (Bind, error) {
	parts := strings.Split(entry, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return Bind{}, fmt.Errorf("bind %q must be \"source:containerPath[:mode]\"", entry)
	}
	source, target := parts[0], parts[1]
	if source == "" {
		return Bind{}, fmt.Errorf("bind %q: the source is empty", entry)
	}
	b := Bind{Source: path.Clean(source), Path: path.Clean(target), Mode: BindReadOnly}
	if len(parts) == 3 {
		b.Mode = BindMode(parts[2])
	}
	switch {
	case !b.FromHost() && hasParentSegment(source):
		return Bind{}, fmt.Errorf("bind %q: a scenario file must stay under the scenario's src/, without \"..\"", entry)
	case !path.IsAbs(target) || hasParentSegment(target):
		return Bind{}, fmt.Errorf("bind %q: container path must be absolute, without \"..\"", entry)
	case b.Path == "/":
		return Bind{}, fmt.Errorf("bind %q: container path must not be the root", entry)
	case !b.FromHost() && strings.HasSuffix(target, "/"):
		return Bind{}, fmt.Errorf("bind %q: container path must name a file, not end with \"/\"", entry)
	}
	switch b.Mode {
	case BindReadOnly:
	case BindCopy:
		if b.FromHost() {
			return Bind{}, fmt.Errorf("bind %q: only a scenario file can be copied; mount a host folder read-only, or with \":rw\" to let the node write it", entry)
		}
	case BindReadWrite:
		if !b.FromHost() {
			return Bind{}, fmt.Errorf("bind %q: a node never writes a scenario file; use \":copy\" to give it its own copy to change", entry)
		}
	default:
		return Bind{}, fmt.Errorf("bind %q: mode %q must be \"ro\", \"copy\" or \"rw\"", entry, b.Mode)
	}
	return b, nil
}

// hasParentSegment reports whether p has a ".." segment.
func hasParentSegment(p string) bool {
	return slices.Contains(strings.Split(p, "/"), "..")
}
