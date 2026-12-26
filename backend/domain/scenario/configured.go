package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// placedNode is one node of a scenario.yaml: the fields its author
// configured, the others being its type's defaults.
type placedNode struct {
	rawNode `yaml:",inline"`
	// configured are the keys the node sets itself, in rawNode's order. A
	// configured field counts even when it is empty.
	configured []string
}

// identityKeys are the keys a node always holds; typeKeys are its type's
// alone. Neither is configurable.
var (
	identityKeys = []string{"id", "name", "type"}
	typeKeys     = []string{"ui", "category"}
)

// nodeKeys are rawNode's YAML keys, by field index.
var nodeKeys = func() []string {
	t := reflect.TypeFor[rawNode]()
	keys := make([]string, t.NumField())
	for i := range keys {
		keys[i], _, _ = strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
	}
	return keys
}()

// configurable reports whether key is a field a node sets for itself.
func configurable(key string) bool {
	return !slices.Contains(identityKeys, key) && !slices.Contains(typeKeys, key)
}

// mode returns rd's mode, none without a device. A node's is its type's alone.
func (rd *rawNetworkDevice) mode() schema.NetworkMode {
	if rd == nil {
		return ""
	}
	return rd.Mode
}

// placeNode returns n as a scenario.yaml holds it: without the values it takes
// from its type, its network device's mode included. A node without a type has
// no defaults, so every field it sets is configured.
func placeNode(n schema.Node) placedNode {
	p := placedNode{rawNode: nodeToRaw(n), configured: n.Configured}
	if n.Type == "" {
		p.configured = nil
	}
	v := reflect.ValueOf(&p.rawNode).Elem()
	for i, key := range nodeKeys {
		switch {
		case n.Type == "" && configurable(key) && !v.Field(i).IsZero():
			p.configured = append(p.configured, key)
		case n.Type != "" && !slices.Contains(identityKeys, key) && !slices.Contains(n.Configured, key):
			v.Field(i).SetZero()
		}
	}
	if n.Type != "" && p.NetworkDevice != nil {
		p.NetworkDevice.Mode = ""
	}
	return p
}

// CheckDefaults refuses a node of one of types that carries, in a field it does
// not configure, another value than its type's, or a network device in another
// mode: the node could not hold it. An unset field or mode reads as the type's.
func CheckDefaults(nodes []schema.Node, types []schema.NodeType) error {
	defaults := make(map[string]rawNode, len(types))
	for _, t := range types {
		defaults[t.ID] = typeToRaw(t.Node)
	}
	for _, n := range nodes {
		if n.Type == "" {
			continue
		}
		raw, def := nodeToRaw(n), defaults[n.Type]
		if d, mode := raw.NetworkDevice, def.NetworkDevice.mode(); d != nil {
			if d.Mode != "" && d.Mode != mode {
				return fmt.Errorf("node %q: network_device.mode %q is not the mode of type %q, which a node cannot change", n.Name, d.Mode, n.Type)
			}
			d.Mode = mode
		}
		sent, unset := reflect.ValueOf(raw), reflect.ValueOf(def)
		for i, key := range nodeKeys {
			if sent.Field(i).IsZero() || !configurable(key) || slices.Contains(n.Configured, key) {
				continue
			}
			// As YAML, where an empty list and an absent one are the same
			got, errGot := yaml.Marshal(sent.Field(i).Interface())
			want, errWant := yaml.Marshal(unset.Field(i).Interface())
			if errGot != nil || errWant != nil || !bytes.Equal(got, want) {
				return fmt.Errorf("node %q: %s is not the default of type %q, and the node does not configure it", n.Name, key, n.Type)
			}
		}
	}
	return nil
}

// MarshalYAML writes the node's identity and its configured fields, empty
// ones included.
func (p placedNode) MarshalYAML() (any, error) {
	out := &yaml.Node{Kind: yaml.MappingNode}
	v := reflect.ValueOf(p.rawNode)
	for i, key := range nodeKeys {
		identity := slices.Contains(identityKeys, key) && !v.Field(i).IsZero()
		if !identity && !slices.Contains(p.configured, key) {
			continue
		}
		var value yaml.Node
		if err := value.Encode(v.Field(i).Interface()); err != nil {
			return nil, fmt.Errorf("node %q: %s: %w", p.Name, key, err)
		}
		out.Content = append(out.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, &value)
	}
	return out, nil
}

// readConfigured fills each node's configured keys from the descriptor data
// it was decoded from.
func readConfigured(data []byte, nodes []placedNode) error {
	var present struct {
		Nodes []map[string]yaml.Node `yaml:"nodes"`
	}
	if err := yaml.Unmarshal(data, &present); err != nil {
		return fmt.Errorf("parse scenario: %w", err)
	}
	for i := range nodes {
		for _, key := range nodeKeys {
			if _, ok := present.Nodes[i][key]; ok && !slices.Contains(identityKeys, key) {
				nodes[i].configured = append(nodes[i].configured, key)
			}
		}
	}
	return nil
}

// resolve returns the whole node: each configured field is the node's, any
// other its type's, and so is the mode of a network device. It refuses a type the
// scenario holds no descriptor of and a configured key that is not configurable.
func (p placedNode) resolve(types Types) (rawNode, error) {
	out, ok := types[p.Type]
	if !ok && p.Type != "" {
		return rawNode{}, fmt.Errorf("node type %q has no descriptor in the scenario", p.Type)
	}
	out.ID, out.Name, out.Type = p.ID, p.Name, p.Type
	from, to := reflect.ValueOf(p.rawNode), reflect.ValueOf(&out).Elem()
	for _, key := range p.configured {
		i := slices.Index(nodeKeys, key)
		if i < 0 || !configurable(key) {
			return rawNode{}, fmt.Errorf("%q is not a field a node configures", key)
		}
		to.Field(i).Set(from.Field(i))
	}
	if p.Type != "" && p.NetworkDevice != nil {
		if p.NetworkDevice.Mode != "" {
			return rawNode{}, errors.New("network_device.mode is not a field a node configures: its type has it")
		}
		device := *p.NetworkDevice
		device.Mode = types[p.Type].NetworkDevice.mode()
		out.NetworkDevice = &device
	}
	return out, nil
}

// Types are the node type descriptors a scenario holds, by type id.
type Types map[string]rawNode

// DecodeTypes decodes a scenario's descriptor files, by type id.
func DecodeTypes(files map[string][]byte) (Types, error) {
	types := make(Types, len(files))
	for id, data := range files {
		rn, err := decodeNodeType(data)
		if err != nil {
			return nil, fmt.Errorf("node type %q: %w", id, err)
		}
		types[id] = rn
	}
	return types, nil
}

// validate checks every descriptor and returns them sorted by id.
func (ts Types) validate() ([]schema.NodeType, error) {
	var out []schema.NodeType
	for _, id := range slices.Sorted(maps.Keys(ts)) {
		node, err := validateType(ts[id], id)
		if err != nil {
			return nil, err
		}
		out = append(out, schema.NodeType{ID: id, Node: node})
	}
	return out, nil
}
