package scenario

import (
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
}

// TypeLoader returns the bytes of node type id's file and whether it was
// found; the store decides where types live.
type TypeLoader func(id string) ([]byte, bool, error)

// NewDescriptor returns the descriptor of an empty scenario.
func NewDescriptor(id, name, description, icon string) *Descriptor {
	return &Descriptor{raw: rawScenario{ID: id, Name: name, Description: description, Icon: icon}}
}

// DecodeDescriptor decodes a scenario.yaml, refusing unknown fields.
func DecodeDescriptor(data []byte) (*Descriptor, error) {
	raw, err := decodeScenario(data)
	if err != nil {
		return nil, err
	}
	return &Descriptor{raw: raw}, nil
}

// Marshal renders the descriptor as scenario.yaml.
func (d *Descriptor) Marshal() ([]byte, error) {
	out, err := yaml.Marshal(d.raw)
	if err != nil {
		return nil, fmt.Errorf("marshal scenario %q: %w", d.raw.ID, err)
	}
	return out, nil
}

// TypeRefs returns the distinct node-type ids the descriptor references, in
// first-seen order.
func (d *Descriptor) TypeRefs() []string {
	seen := make(map[string]bool)
	var ids []string
	for _, n := range d.raw.Nodes {
		if n.Type != "" && !seen[n.Type] {
			seen[n.Type] = true
			ids = append(ids, n.Type)
		}
	}
	return ids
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

// SetTopology replaces the topology, writing each node as its id (its name
// when it has none), its type reference and its overrides, and dropping
// layout entries of absent nodes and buses. A
// node whose type is missing or no longer loads is written in full with its
// reference kept, so Resolve reports it. A node's ui, its type's, is never
// written.
func (d *Descriptor) SetTopology(t schema.Topology, load TypeLoader) {
	raw := rawTypeLoader(load)
	types := cachedLoader(func(id string) (rawNode, bool, error) {
		base, found, err := raw(id)
		return normalizedType(base), found, err
	})
	nodes := make([]rawNode, len(t.Nodes))
	for i, n := range t.Nodes {
		full := nodeToRaw(n)
		// Write a defaulted id, so a later rename keeps it.
		full.ID = nodeID(n)
		full.UI = nil
		nodes[i] = full
		if n.Type == "" {
			continue
		}
		if base, found, err := types(n.Type); err == nil && found {
			nodes[i] = onlyOverrides(full, base)
		}
	}
	d.raw.Signals = toRawSignals(t.Signals)
	d.raw.Nodes = nodes
	d.raw.Links = toRawLinks(t.Links)
	d.raw.Buses = toRawBuses(t.Buses)
	d.raw.Layout = toRawLayout(t.Layout, t.Nodes)
	d.raw.BusLayout = toRawBusLayout(t.BusLayout, t.Buses)
	d.raw.Annotations = toRawAnnotations(t.Annotations, t.Nodes)
}

// Resolve overlays each node on the type it references, loaded once per id
// through load, and validates the resulting scenario.
func (d *Descriptor) Resolve(load TypeLoader) (*schema.Scenario, error) {
	resolved, err := d.raw.resolveTypes(rawTypeLoader(load))
	if err != nil {
		return nil, err
	}
	return resolved.validate()
}

// rawTypeLoader decodes the type files load returns, loading each id once.
func rawTypeLoader(load TypeLoader) typeLoader {
	return cachedLoader(func(id string) (rawNode, bool, error) {
		if !ValidID(id) {
			return rawNode{}, false, fmt.Errorf("invalid node type id %q", id)
		}
		data, found, err := load(id)
		if err != nil || !found {
			return rawNode{}, found, err
		}
		rn, err := decodeNodeType(data)
		if err != nil {
			return rawNode{}, false, fmt.Errorf("node type %q: %w", id, err)
		}
		return rn, true, nil
	})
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
var typeIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// ValidateTypeBody checks id against the authored-type id rule and body
// with the decode a read applies, so an accepted body always loads.
func ValidateTypeBody(id string, body []byte) error {
	if !ValidTypeID(id) {
		return fmt.Errorf("invalid node type id %q", id)
	}
	_, err := DecodeType(body, id, "")
	return err
}

// ValidTypeID reports whether id matches the authored-type id rule.
func ValidTypeID(id string) bool {
	return typeIDPattern.MatchString(id)
}

// DecodeType turns a type file into a validated NodeType named id; a type
// file must not carry a name or a node id of its own, which the referencing
// node supplies, nor a provider's API key: a type is a shared template and
// its values are public.
func DecodeType(data []byte, id, category string) (schema.NodeType, error) {
	rn, err := decodeNodeType(data)
	if err != nil {
		return schema.NodeType{}, fmt.Errorf("node type %q: %w", id, err)
	}
	if rn.Name != "" || rn.ID != "" {
		return schema.NodeType{}, fmt.Errorf("node type %q: a type must not set name or id; the referencing node supplies them", id)
	}
	rn.Name = id
	node, err := rn.validate()
	if err != nil {
		return schema.NodeType{}, fmt.Errorf("node type %q: %w", id, err)
	}
	if slices.ContainsFunc(node.ModelProviders, func(p schema.ModelProvider) bool { return p.APIKey != "" }) {
		return schema.NodeType{}, fmt.Errorf("node type %q: a type must not set a provider's api_key; set it on each node that uses the type", id)
	}
	catalog, err := rn.PackageCatalog.toCatalog()
	if err != nil {
		return schema.NodeType{}, fmt.Errorf("node type %q: %w", id, err)
	}
	return schema.NodeType{ID: id, Category: category, Node: node, Catalog: catalog}, nil
}

// KeepCatalog carries current's package_catalog into body when body has
// none: the node editor renders a type's node, never its catalog.
func KeepCatalog(current, body []byte) ([]byte, error) {
	var old, next rawNode
	if err := yaml.Unmarshal(current, &old); err != nil || old.PackageCatalog == nil {
		return body, nil
	}
	if err := yaml.Unmarshal(body, &next); err != nil {
		return nil, fmt.Errorf("decode node type: %w", err)
	}
	if next.PackageCatalog != nil {
		return body, nil
	}
	next.PackageCatalog = old.PackageCatalog
	out, err := yaml.Marshal(next)
	if err != nil {
		return nil, fmt.Errorf("encode node type: %w", err)
	}
	return out, nil
}

// WithCategory appends a top-level `category:` to a type file that declares
// none, so the category its library folder gives it travels with the file.
// The original bytes are kept verbatim; data that does not decode is
// returned as is, for the type's own decoding to report.
func WithCategory(data []byte, category string) []byte {
	if category == "" {
		return data
	}
	rn, err := decodeNodeType(data)
	if err != nil || rn.Category != "" {
		return data
	}
	line, err := yaml.Marshal(map[string]string{"category": category})
	if err != nil {
		return data
	}
	out := append([]byte{}, data...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, line...)
}
