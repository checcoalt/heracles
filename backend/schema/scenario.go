package schema

import (
	"regexp"
	"slices"
)

// Scenario is a validated scenario descriptor. Its id is the name of its
// directory, which the descriptor does not repeat.
type Scenario struct {
	Name        string
	Description string
	Icon        string
	Topology
}

// Topology is the editable part of a scenario: everything but its identity
// and metadata.
type Topology struct {
	// Types are the descriptors of the node types the nodes name. Their
	// values are public, so no secret is taken out of them.
	Types   []NodeType
	Signals []Signal
	Nodes   []Node
	Links   []Link
	Buses   []Bus
	Layout  map[string]NodeLayout
	// BusLayout maps a bus's name to its canvas-only screen position.
	BusLayout   map[string]BusLayout
	Annotations []Annotation
}

// HasActor reports whether any node of sc is an AI actor.
func (sc *Scenario) HasActor() bool {
	return slices.ContainsFunc(sc.Nodes, func(n Node) bool { return n.Actor })
}

// Signal is a validated analog signal definition: its scenario-unique id.
type Signal struct {
	ID string `yaml:"id,omitempty"`
}

// InterfaceLayout is where the canvas draws one declared interface; the
// interface itself (address, MAC) is the node's (Node.Interfaces).
type InterfaceLayout struct {
	Name      string `yaml:"name,omitempty"`
	Placement string `yaml:"placement,omitempty"`
	// Bus names the bus a CAN interface taps; empty for any other,
	// or for one paired with its bus by order.
	Bus string `yaml:"bus,omitempty"`
}

// BusLayout is a bus trunk's canvas-only screen position.
type BusLayout struct {
	X float64 `yaml:"x,omitempty"`
	Y float64 `yaml:"y,omitempty"`
}

// NodeLayout is a node's canvas-only screen position.
type NodeLayout struct {
	X          float64           `yaml:"x,omitempty"`
	Y          float64           `yaml:"y,omitempty"`
	Interfaces []InterfaceLayout `yaml:"interfaces,omitempty"`
}

// NodeType is one reusable node body, of the shared library or carried by a
// scenario. Custom, Revision and LoadError are set only on a type listed from
// the library.
type NodeType struct {
	ID   string
	Node Node
	// Custom marks a type of the user's own.
	Custom bool
	// Revision is a digest of the type file's content: the expected
	// revision an update of the type must name.
	Revision string
	// LoadError is why the type cannot be used; Node is then empty.
	LoadError string
}

// ProtocolType is one entry in the shared protocol library.
type ProtocolType struct {
	// ID is the descriptor's file name, which the file does not repeat.
	ID     string         `yaml:"-"`
	Label  string         `yaml:"label"`
	Roles  []ProtocolRole `yaml:"roles"`
	Config []FieldSpec    `yaml:"config"`
	// AddressFormat is the form of a signal's address, shown to the user.
	AddressFormat string `yaml:"address_format"`
}

// ProtocolRole is one role a protocol offers.
type ProtocolRole struct {
	ID    string `yaml:"id"`
	Label string `yaml:"label"`
}

// FieldKind is the value type of a FieldSpec, which picks its editor widget.
type FieldKind string

// The field kinds.
const (
	FieldKindString  FieldKind = "string"
	FieldKindInteger FieldKind = "integer"
	FieldKindFloat   FieldKind = "float"
	FieldKindBoolean FieldKind = "boolean"
	FieldKindEnum    FieldKind = "enum"
	// FieldKindCANBus names a scenario CAN bus the node is a member of.
	FieldKindCANBus FieldKind = "can_bus"
	// FieldKindBusMember names another member of the bus the binding's
	// FieldKindCANBus field names.
	FieldKindBusMember FieldKind = "bus_member"
)

// allFieldKinds lists every FieldKind value.
var allFieldKinds = []FieldKind{
	FieldKindString, FieldKindInteger, FieldKindFloat, FieldKindBoolean, FieldKindEnum,
	FieldKindCANBus, FieldKindBusMember,
}

// Valid reports whether k is one of the known field kinds.
func (k FieldKind) Valid() bool {
	return slices.Contains(allFieldKinds, k)
}

// FieldSpec describes one setting of a protocol binding. A Secret one holds a
// credential: ExtractSecrets keeps its value out of the source.
type FieldSpec struct {
	Key      string         `yaml:"key"`
	Label    string         `yaml:"label"`
	Kind     FieldKind      `yaml:"kind"`
	Unit     string         `yaml:"unit"`
	Default  string         `yaml:"default"`
	Required bool           `yaml:"required"`
	Roles    []string       `yaml:"roles"`
	Min      *float64       `yaml:"min"`
	Max      *float64       `yaml:"max"`
	Options  []FieldOption  `yaml:"options"`
	Pattern  *regexp.Regexp `yaml:"pattern"`
	Secret   bool           `yaml:"secret"`
}

// FieldOption is one choice of a FieldSpec of FieldKindEnum.
type FieldOption struct {
	Value string `yaml:"value"`
	Label string `yaml:"label"`
}
