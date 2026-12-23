package schema

import "slices"

// Scenario is a validated scenario descriptor.
type Scenario struct {
	ID          string
	Name        string
	Description string
	Icon        string
	Signals     []Signal
	Nodes       []Node
	Links       []Link
	Buses       []Bus
	Layout      map[string]NodeLayout
	// BusLayout maps a bus's name to its canvas-only screen position.
	BusLayout   map[string]BusLayout
	Annotations []Annotation
}

// Topology is the editable part of a scenario: everything but its identity
// and metadata.
type Topology struct {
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

// Topology returns sc's editable part.
func (sc *Scenario) Topology() Topology {
	return Topology{Signals: sc.Signals, Nodes: sc.Nodes, Links: sc.Links, Buses: sc.Buses, Layout: sc.Layout, BusLayout: sc.BusLayout, Annotations: sc.Annotations}
}

// Signal is a validated analog signal definition: its scenario-unique id.
type Signal struct {
	ID string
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
	X, Y       float64
	Interfaces []InterfaceLayout
}

// PackageCatalog is a buildable node type's suggested-package catalog: named
// UI sections and the flat list of packages, each tagged with its section.
type PackageCatalog struct {
	Version    int
	Categories []PackageCategory
	Entries    []PackageEntry
}

// PackageCategory is one named UI section of a PackageCatalog.
type PackageCategory struct {
	ID    string
	Label string
}

// PackageEcosystem is which package manager installs a PackageEntry.
type PackageEcosystem string

const (
	// PackageEcosystemApt installs via apt.
	PackageEcosystemApt PackageEcosystem = "apt"
	// PackageEcosystemPip installs via pip.
	PackageEcosystemPip PackageEcosystem = "pip"
)

// allPackageEcosystems lists every PackageEcosystem value.
var allPackageEcosystems = []PackageEcosystem{PackageEcosystemApt, PackageEcosystemPip}

// Valid reports whether e is one of the known package ecosystems.
func (e PackageEcosystem) Valid() bool {
	return slices.Contains(allPackageEcosystems, e)
}

// PackageEntry is one package a PackageCatalog offers as a toggle.
type PackageEntry struct {
	Name string
	// Category is a PackageCategory.ID of the same catalog.
	Category  string
	Ecosystem PackageEcosystem
	// Default selects the package when the node is first placed.
	Default bool
	// RequiresCap lists the capabilities the package needs at run time; the
	// editor surfaces them, the framework never grants them on its own.
	RequiresCap []Capability
}

// NodeType is one reusable node body in the shared library.
type NodeType struct {
	ID       string
	Category string
	Node     Node
	Catalog  *PackageCatalog
	// Revision is a digest of the type file's content: the expected
	// revision an update of the type must name.
	Revision string
}

// ProtocolType is one entry in the shared protocol library.
type ProtocolType struct {
	ID      string
	UI      NodeUI
	Runtime ProtocolRuntime
	Roles   []ProtocolRole
	Config  []FieldSpec
	Signals SignalSchema
}

// ProtocolRuntime documents where a protocol's implementation lives.
type ProtocolRuntime struct {
	Module string `yaml:"module"`
	Class  string `yaml:"class"`
}

// ProtocolRole is one role a protocol offers.
type ProtocolRole struct {
	ID          string `yaml:"id"`
	Label       string `yaml:"label"`
	Description string `yaml:"description"`
}

// FieldKind is the value type of a FieldSpec, which picks its editor widget.
type FieldKind string

// The field kinds.
const (
	FieldKindString   FieldKind = "string"
	FieldKindInteger  FieldKind = "integer"
	FieldKindFloat    FieldKind = "float"
	FieldKindBoolean  FieldKind = "boolean"
	FieldKindEnum     FieldKind = "enum"
	FieldKindDuration FieldKind = "duration"
	// FieldKindCANBus names a scenario CAN bus the node is a member of.
	FieldKindCANBus FieldKind = "can_bus"
	// FieldKindBusMember names another member of the bus the binding's
	// FieldKindCANBus field names.
	FieldKindBusMember FieldKind = "bus_member"
)

// allFieldKinds lists every FieldKind value.
var allFieldKinds = []FieldKind{
	FieldKindString, FieldKindInteger, FieldKindFloat, FieldKindBoolean, FieldKindEnum,
	FieldKindDuration, FieldKindCANBus, FieldKindBusMember,
}

// Valid reports whether k is one of the known field kinds.
func (k FieldKind) Valid() bool {
	return slices.Contains(allFieldKinds, k)
}

// FieldSpec describes one config field or one signal-table column. A Secret
// config field holds a credential: ExtractSecrets keeps its value out of the source.
type FieldSpec struct {
	Key      string        `yaml:"key"`
	Label    string        `yaml:"label"`
	Kind     FieldKind     `yaml:"kind"`
	Unit     string        `yaml:"unit"`
	Default  string        `yaml:"default"`
	Required bool          `yaml:"required"`
	Roles    []string      `yaml:"roles"`
	Min      *float64      `yaml:"min"`
	Max      *float64      `yaml:"max"`
	Step     *float64      `yaml:"step"`
	Options  []FieldOption `yaml:"options"`
	Pattern  string        `yaml:"pattern"`
	Secret   bool          `yaml:"secret"`
}

// FieldOption is one choice of a FieldSpec of FieldKindEnum.
type FieldOption struct {
	Value string `yaml:"value"`
	Label string `yaml:"label"`
}

// SignalSchema describes the per-signal table a protocol's config UI renders.
type SignalSchema struct {
	Label   string        `yaml:"label"`
	Address AddressSchema `yaml:"address"`
	Fields  []FieldSpec   `yaml:"fields"`
}

// AddressSchema documents how a signal's structured field values compose into an address string.
type AddressSchema struct {
	Template string `yaml:"template"`
	Pattern  string `yaml:"pattern"`
}
