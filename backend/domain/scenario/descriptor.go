package scenario

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"unicode/utf8"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// Descriptor is a decoded scenario.yaml: what a store reads, edits and
// writes back without touching the on-disk grammar itself.
type Descriptor struct {
	raw rawScenario
	// types are the descriptors of the node types its nodes name.
	types Types
}

// NewDescriptor returns the descriptor of an empty scenario.
func NewDescriptor(name string) *Descriptor {
	return &Descriptor{raw: rawScenario{Name: name}}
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
		return nil, fmt.Errorf("marshal scenario: %w", err)
	}
	return out, nil
}

// maxDescription is the longest description written, in characters: a list
// shows it whole.
const maxDescription = 280

// SetMetadata replaces the description and icon; a description over
// maxDescription is ErrInvalidContent.
func (d *Descriptor) SetMetadata(description, icon string) error {
	if n := utf8.RuneCountInString(description); n > maxDescription {
		return fmt.Errorf("%w: the description has %d characters, over the limit of %d", ErrInvalidContent, n, maxDescription)
	}
	d.raw.Description, d.raw.Icon = description, icon
	return nil
}

// Rename replaces the name and keeps everything else, the description and icon
// included.
func (d *Descriptor) Rename(name string) {
	d.raw.Name = name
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

// ExtractSecrets takes the descriptor's clear secrets out of it, keys naming
// those of protocol bindings, and returns them by path, a schema.RedactedSecret
// left in the place of each.
func (d *Descriptor) ExtractSecrets(keys schema.SecretConfigKeys) map[string]string {
	return schema.ExtractSecrets(&d.raw, keys)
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

// setTypes makes the types those t's nodes name, as t has them or, for one it
// does not send, as the scenario does. A type found in neither is left out, for
// validation to report.
func (d *Descriptor) setTypes(t schema.Topology) {
	known := Types{}
	maps.Copy(known, d.types)
	for _, nt := range t.Types {
		known[nt.ID] = typeToRaw(nt.Node)
	}
	d.types = Types{}
	for _, n := range t.Nodes {
		if rn, ok := known[n.Type]; ok {
			d.types[n.Type] = rn
		}
	}
}

// Types returns the scenario's node type descriptors.
func (d *Descriptor) Types() Types {
	return d.types
}

// TypeFiles renders the files of the scenario's node types, by type id.
func (d *Descriptor) TypeFiles() (map[string][]byte, error) {
	files := map[string][]byte{}
	for id, rn := range d.types {
		data, err := yaml.Marshal(rn)
		if err != nil {
			return nil, fmt.Errorf("encode node type %q: %w", id, err)
		}
		files[id] = data
	}
	return files, nil
}

// idPattern is the scenario id rule. An id is a directory name and part of the
// Docker names a deploy derives (heracles-<id>-<node>); it never starts with a
// dot, which marks what Heracles stages beside the scenarios.
var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// ValidID reports whether id can name a scenario: 1 to 48 lowercase letters,
// digits and hyphens, starting with a letter or a digit.
func ValidID(id string) bool {
	return idPattern.MatchString(id)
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

// nodeID returns n's id, or its name when it has none: who writes a
// scenario.yaml by hand need not make ids up.
func nodeID(n schema.Node) string {
	if n.ID == "" {
		return n.Name
	}
	return n.ID
}

// typeIDPattern is the id rule of a node type.
var typeIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// ValidateTypeBody checks id against the node type id rule and body
// with the decode a read applies, so an accepted body always loads. A refusal
// is ErrInvalidContent.
func ValidateTypeBody(id string, body []byte) error {
	if _, err := DecodeType(body, id, ""); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidContent, err)
	}
	return nil
}

// CheckTypeID refuses an id that cannot name a node type, saying the rule.
func CheckTypeID(id string) error {
	if !typeIDPattern.MatchString(id) {
		return fmt.Errorf("invalid node type id %q: it is a lowercase letter, then lowercase letters, digits, '_' and '-', at most 63 characters", id)
	}
	return nil
}

// DecodeType turns the file of node type id into its validated node, the
// defaults of the nodes that name the type, which takes category when the file
// declares none. A type file must not carry a name or a node id, which each
// node supplies, nor a provider's API key: a type is a shared template and
// its values are public.
func DecodeType(data []byte, id, category string) (schema.Node, error) {
	rn, err := decodeNodeType(data)
	if err != nil {
		return schema.Node{}, fmt.Errorf("node type %q: %w", id, err)
	}
	rn.Category = cmp.Or(rn.Category, category)
	return validateType(rn, id)
}

// validateType turns the decoded file of type id into its node, as DecodeType
// says.
func validateType(rn rawNode, id string) (schema.Node, error) {
	if err := CheckTypeID(id); err != nil {
		return schema.Node{}, err
	}
	if rn.Name != "" || rn.ID != "" {
		return schema.Node{}, fmt.Errorf("node type %q: a type must not set name or id; the referencing node supplies them", id)
	}
	// Validated under the type's id, as a node must have a name
	rn.Name = id
	node, err := rn.validate()
	if err != nil {
		return schema.Node{}, fmt.Errorf("node type %q: %w", id, err)
	}
	if slices.ContainsFunc(node.ModelProviders, func(p schema.ModelProvider) bool { return p.APIKey != "" }) {
		return schema.Node{}, fmt.Errorf("node type %q: a type must not set a provider's api_key; set it on each node that uses the type", id)
	}
	node.Name = ""
	return node, nil
}
