package scenario

import (
	"bytes"
	"cmp"
	"fmt"
	"regexp"
	"slices"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// Descriptor is a decoded scenario.yaml: what a store reads, edits and
// writes back without touching the on-disk grammar itself.
type Descriptor struct {
	raw rawScenario
	// types are the descriptors of the node types its nodes name.
	types Types
	// changedTypes are the types SetTopology added or replaced.
	changedTypes map[string]bool
}

// NewDescriptor returns the descriptor of an empty scenario.
func NewDescriptor(id, name, description, icon string) *Descriptor {
	return &Descriptor{raw: rawScenario{ID: id, Name: name, Description: description, Icon: icon}}
}

// DecodeDescriptor decodes a scenario.yaml whose nodes take their defaults
// from types, refusing unknown fields.
func DecodeDescriptor(data []byte, types Types) (*Descriptor, error) {
	raw, err := decodeScenario(data)
	if err != nil {
		return nil, err
	}
	return &Descriptor{raw: raw, types: types}, nil
}

// Marshal renders the descriptor as scenario.yaml.
func (d *Descriptor) Marshal() ([]byte, error) {
	out, err := yaml.Marshal(d.raw)
	if err != nil {
		return nil, fmt.Errorf("marshal scenario %q: %w", d.raw.ID, err)
	}
	return out, nil
}

// SetMetadata replaces the description and icon.
func (d *Descriptor) SetMetadata(description, icon string) {
	d.raw.Description, d.raw.Icon = description, icon
}

// SetIdentity replaces the id, name, description and icon: a copy of
// another scenario's source becomes a scenario of its own.
func (d *Descriptor) SetIdentity(id, name, description, icon string) {
	d.raw.ID, d.raw.Name = id, name
	d.SetMetadata(description, icon)
}

// Rename replaces the id and name and keeps everything else: a duplicate of
// a scenario keeps its description and icon.
func (d *Descriptor) Rename(id, name string) {
	d.raw.ID, d.raw.Name = id, name
}

// SetTopology replaces the topology, writing each node's configured fields
// and its id (its name when it has none), and dropping layout entries of
// absent nodes and buses. The types become the ones the nodes name (setTypes).
func (d *Descriptor) SetTopology(t schema.Topology) {
	nodes := make([]placedNode, len(t.Nodes))
	for i, n := range t.Nodes {
		nodes[i] = placeNode(n)
		// Write a defaulted id, so a later rename keeps it.
		nodes[i].ID = nodeID(n)
	}
	d.setTypes(t)
	d.raw.Signals = t.Signals
	d.raw.Nodes = nodes
	d.raw.Links = toRawLinks(t.Links)
	d.raw.Buses = toRawBuses(t.Buses)
	d.raw.Layout = toRawLayout(t.Layout, t.Nodes)
	d.raw.BusLayout = toRawBusLayout(t.BusLayout, t.Buses)
	d.raw.Annotations = toRawAnnotations(t.Annotations, t.Nodes)
}

// FillSecrets replaces each schema.RedactedSecret of the descriptor whose path
// has a value in secrets, and returns how many it replaced.
func (d *Descriptor) FillSecrets(secrets map[string]string) int {
	return schema.FillSecrets(&d.raw, secrets)
}

// Scenario validates the descriptor and returns the scenario it holds.
func (d *Descriptor) Scenario() (*schema.Scenario, error) {
	return d.raw.validate(d.types)
}

// setTypes keeps the types t's nodes name. One the scenario holds stays as its
// author wrote it unless t's differs, so what a client shows is what is
// saved. A type found in neither is left out, for validation to report.
func (d *Descriptor) setTypes(t schema.Topology) {
	held := d.types
	d.types = Types{}
	for _, nt := range t.Types {
		if !slices.ContainsFunc(t.Nodes, func(n schema.Node) bool { return n.Type == nt.ID }) {
			continue
		}
		if was, err := validateType(held[nt.ID], nt.ID, ""); err == nil && sameType(was.Node, nt.Node) {
			continue
		}
		d.types[nt.ID] = typeToRaw(nt.Node)
		if d.changedTypes == nil {
			d.changedTypes = map[string]bool{}
		}
		d.changedTypes[nt.ID] = true
	}
	for _, n := range t.Nodes {
		if rn, ok := held[n.Type]; ok {
			if _, sent := d.types[n.Type]; !sent {
				d.types[n.Type] = rn
			}
		}
	}
}

// sameType reports whether two types write the same file.
func sameType(a, b schema.Node) bool {
	left, errLeft := EncodeType(a)
	right, errRight := EncodeType(b)
	return errLeft == nil && errRight == nil && bytes.Equal(left, right)
}

// Types returns the scenario's node type descriptors.
func (d *Descriptor) Types() Types {
	return d.types
}

// TypeFiles renders, by type id, the descriptors SetTopology added or
// replaced.
func (d *Descriptor) TypeFiles() (map[string][]byte, error) {
	files := map[string][]byte{}
	for id, rn := range d.types {
		if !d.changedTypes[id] {
			continue
		}
		data, err := yaml.Marshal(rn)
		if err != nil {
			return nil, fmt.Errorf("encode node type %q: %w", id, err)
		}
		files[id] = data
	}
	return files, nil
}

// maxIDLen bounds a scenario or node-type id well below Linux's 255-byte
// filename limit so staging directories and Docker names never overflow.
const maxIDLen = 128

// idPattern is the Docker object-name charset: deploy derives container and
// network names (heracles-<id>-<node>) from the id without sanitising it.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// ValidID reports whether id can name a scenario or a node type: a single
// path element of at most maxIDLen bytes made only of characters a Docker
// object name accepts.
func ValidID(id string) bool {
	return len(id) <= maxIDLen && id != "." && id != ".." && idPattern.MatchString(id)
}

// maxNodeIDLen bounds a node id: room for any client-generated identifier
// (a UUID, a nanoid) and for every name a deployable node can carry, whose
// container hostname Linux limits to 64 bytes.
const maxNodeIDLen = 128

// nodeIDPattern is the node id charset: the node name charset, plus a
// leading '_' or '-' for generated ids; never "." or "..".
var nodeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

// validNodeID reports whether id can be a node's id: 1 to maxNodeIDLen
// letters, digits, '_', '.' and '-', not starting with '.'.
func validNodeID(id string) bool {
	return len(id) <= maxNodeIDLen && nodeIDPattern.MatchString(id)
}

// nodeID returns n's id, or its name when it has none: the id a node
// written before ids existed reads with.
func nodeID(n schema.Node) string {
	if n.ID == "" {
		return n.Name
	}
	return n.ID
}

// typeIDPattern is the id rule of a user-authored node type.
var typeIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// ValidateTypeBody checks id against the authored-type id rule and body
// with the decode a read applies, so an accepted body always loads. A refusal
// is ErrInvalidContent.
func ValidateTypeBody(id string, body []byte) error {
	if !ValidTypeID(id) {
		return fmt.Errorf("%w: invalid node type id %q", ErrInvalidContent, id)
	}
	if _, err := DecodeType(body, id, ""); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidContent, err)
	}
	return nil
}

// ValidTypeID reports whether id matches the authored-type id rule.
func ValidTypeID(id string) bool {
	return typeIDPattern.MatchString(id)
}

// DecodeType turns a type file into a validated NodeType named id. Its node,
// the defaults of the nodes that name it, takes category when the file
// declares none. A type file must not carry a name or a node id, which each
// node supplies, nor a provider's API key: a type is a shared template and
// its values are public.
func DecodeType(data []byte, id, category string) (schema.NodeType, error) {
	rn, err := decodeNodeType(data)
	if err != nil {
		return schema.NodeType{}, fmt.Errorf("node type %q: %w", id, err)
	}
	return validateType(rn, id, category)
}

// validateType turns a decoded type file into a NodeType, as DecodeType says.
func validateType(rn rawNode, id, category string) (schema.NodeType, error) {
	if rn.Name != "" || rn.ID != "" {
		return schema.NodeType{}, fmt.Errorf("node type %q: a type must not set name or id; the referencing node supplies them", id)
	}
	rn.Name = id
	rn.Category = cmp.Or(rn.Category, category)
	node, err := rn.validate()
	if err != nil {
		return schema.NodeType{}, fmt.Errorf("node type %q: %w", id, err)
	}
	if slices.ContainsFunc(node.ModelProviders, func(p schema.ModelProvider) bool { return p.APIKey != "" }) {
		return schema.NodeType{}, fmt.Errorf("node type %q: a type must not set a provider's api_key; set it on each node that uses the type", id)
	}
	return schema.NodeType{ID: id, Category: category, Node: node}, nil
}
