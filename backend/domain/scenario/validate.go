package scenario

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"heracles/backend/schema"
)

// validate turns a decoded descriptor into a Scenario: node types, signals,
// nodes over their types, links, buses, then the canvas-only layout and
// annotations. It refuses what no scenario can hold; the conflicts between
// nodes, links and buses are DeployProblems's.
func (rs rawScenario) validate(types Types) (*schema.Scenario, error) {
	if rs.ID == "" {
		return nil, errors.New("scenario id is required")
	}
	sc := &schema.Scenario{ID: rs.ID, Name: rs.Name, Description: rs.Description, Icon: rs.Icon}
	var err error
	if sc.Types, err = types.validate(); err != nil {
		return nil, err
	}
	if sc.Signals, err = validateSignals(rs.Signals); err != nil {
		return nil, err
	}
	if sc.Nodes, err = validateNodes(rs.Nodes, types); err != nil {
		return nil, err
	}
	byName := make(map[string]schema.Node, len(sc.Nodes))
	for _, n := range sc.Nodes {
		byName[n.Name] = n
	}
	if sc.Links, err = validateLinks(rs.Links, byName); err != nil {
		return nil, err
	}
	if sc.Buses, err = validateBuses(rs.Buses, byName); err != nil {
		return nil, err
	}
	sc.Layout = rs.Layout
	sc.BusLayout = rs.BusLayout
	if sc.Annotations, err = validateAnnotations(rs.Annotations, byName); err != nil {
		return nil, err
	}
	return sc, nil
}

// validateSignals checks each signal and refuses a duplicate id.
func validateSignals(raw []rawSignal) ([]schema.Signal, error) {
	seen := make(map[string]bool, len(raw))
	for i, sig := range raw {
		if sig.ID == "" {
			return nil, fmt.Errorf("signal %d: id is required", i)
		}
		if seen[sig.ID] {
			return nil, fmt.Errorf("duplicate signal id %q", sig.ID)
		}
		seen[sig.ID] = true
	}
	return nilIfEmpty(raw), nil
}

// validateNodes checks each node, completed by its type, and refuses a
// duplicate name or id, or a bus runtime, which a node type may carry but a
// scenario node may not. A node without an id takes its name as id.
func validateNodes(raw []placedNode, types Types) ([]schema.Node, error) {
	var out []schema.Node
	names := make(map[string]bool, len(raw))
	ids := make(map[string]bool, len(raw))
	for i, rn := range raw {
		whole, err := rn.resolve(types)
		if err != nil {
			return nil, fmt.Errorf("node %d (%q): %w", i, rn.Name, err)
		}
		node, err := whole.validate()
		if err != nil {
			return nil, fmt.Errorf("node %d (%q): %w", i, rn.Name, err)
		}
		if node.Type != "" {
			node.Configured = slices.Sorted(slices.Values(rn.configured))
		}
		if node.Runtime == schema.RuntimeBus {
			return nil, fmt.Errorf("node %d (%q): runtime %q is a shared medium, not a node; declare it under the scenario's `buses:` block instead", i, rn.Name, node.Runtime)
		}
		if names[node.Name] {
			return nil, fmt.Errorf("duplicate node name %q", node.Name)
		}
		names[node.Name] = true
		node.ID = nodeID(node)
		if !validNodeID(node.ID) {
			return nil, fmt.Errorf("node %d (%q): id %q must be 1 to %d characters, start with a letter, a digit, '_' or '-', and hold only letters, digits, '_', '.' and '-'", i, rn.Name, node.ID, maxNodeIDLen)
		}
		if ids[node.ID] {
			return nil, fmt.Errorf("node %d (%q): duplicate node id %q", i, rn.Name, node.ID)
		}
		ids[node.ID] = true
		out = append(out, node)
	}
	return out, nil
}

// validateLinks checks each link against the nodes. A wired interface without
// one is an unplugged card, address and all.
func validateLinks(raw []rawLink, byName map[string]schema.Node) ([]schema.Link, error) {
	var out []schema.Link
	for i, rl := range raw {
		link, err := rl.validate(byName)
		if err != nil {
			return nil, fmt.Errorf("link %d: %w", i, err)
		}
		out = append(out, link)
	}
	return out, nil
}

// validateBuses checks each bus against the nodes, refusing a duplicate
// name.
func validateBuses(raw []rawBus, byName map[string]schema.Node) ([]schema.Bus, error) {
	var out []schema.Bus
	names := make(map[string]bool, len(raw))
	for i, rb := range raw {
		bus, err := rb.validate(byName)
		if err != nil {
			return nil, fmt.Errorf("bus %d: %w", i, err)
		}
		if names[bus.Name] {
			return nil, fmt.Errorf("bus %d: duplicate bus name %q", i, bus.Name)
		}
		names[bus.Name] = true
		out = append(out, bus)
	}
	return out, nil
}

// validateAnnotations checks each canvas annotation; an arrow anchor must
// name a node of byName.
func validateAnnotations(raw []rawAnnotation, byName map[string]schema.Node) ([]schema.Annotation, error) {
	for i, a := range raw {
		if err := validateAnnotation(a, byName); err != nil {
			return nil, fmt.Errorf("annotation %d: %w", i, err)
		}
	}
	return nilIfEmpty(raw), nil
}

// uniqueNonEmpty checks that every item is non-empty and no two are equal,
// returning the slice unchanged on success. what names the item kind for errors.
func uniqueNonEmpty(what string, items []string) ([]string, error) {
	seen := make(map[string]bool, len(items))
	for _, s := range items {
		if s == "" {
			return nil, fmt.Errorf("%s name must not be empty", what)
		}
		if seen[s] {
			return nil, fmt.Errorf("duplicate %s %q", what, s)
		}
		seen[s] = true
	}
	return items, nil
}

// parsePositiveDuration parses a required, strictly positive duration of at
// least one millisecond (the runner's resolution); field names it in errors.
func parsePositiveDuration(field, s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", field, s, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s must be positive, got %s", field, d)
	}
	if d < time.Millisecond {
		return 0, fmt.Errorf("%s must be at least 1ms, got %s", field, d)
	}
	return d, nil
}

// fieldBusUse is one list of field-bus signal names a node exchanges,
// labelled for an error message; input marks a list the node reads from the
// bus.
type fieldBusUse struct {
	kind  string
	ids   []string
	input bool
}

// fieldBusUses returns the field-bus signal lists n exchanges: a plant's
// sensors and actuators, a controller's or an openplc node's inputs and
// outputs.
func fieldBusUses(n schema.Node) []fieldBusUse {
	switch {
	case n.Plant != nil:
		return []fieldBusUse{{"plant sensor", n.Plant.Sensors, false}, {"plant actuator", n.Plant.Actuators, true}}
	case n.Controller != nil:
		return []fieldBusUse{{"controller input", n.Controller.Inputs, true}, {"controller output", n.Controller.Outputs, false}}
	case n.OpenPLC != nil:
		return []fieldBusUse{{"openplc input", n.OpenPLC.Inputs, true}, {"openplc output", n.OpenPLC.Outputs, false}}
	}
	return nil
}
