package scenario

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"heracles/backend/schema"
)

// validate turns a decoded descriptor into a Scenario: signals, nodes,
// links and buses one by one, then the rules spanning several of them, then
// the canvas-only layout and annotations.
func (rs rawScenario) validate() (*schema.Scenario, error) {
	if rs.ID == "" {
		return nil, errors.New("scenario id is required")
	}
	sc := &schema.Scenario{ID: rs.ID, Name: rs.Name, Description: rs.Description, Icon: rs.Icon}
	var err error
	if sc.Signals, err = validateSignals(rs.Signals); err != nil {
		return nil, err
	}
	if sc.Nodes, err = validateNodes(rs.Nodes); err != nil {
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
	if err := validateCrossRefs(sc); err != nil {
		return nil, err
	}
	sc.Layout = layoutFromRaw(rs.Layout)
	sc.BusLayout = busLayoutFromRaw(rs.BusLayout)
	if sc.Annotations, err = validateAnnotations(rs.Annotations, byName); err != nil {
		return nil, err
	}
	return sc, nil
}

// validateSignals checks each signal and refuses a duplicate id.
func validateSignals(raw []rawSignal) ([]schema.Signal, error) {
	var out []schema.Signal
	seen := make(map[string]bool, len(raw))
	for i, rawSig := range raw {
		sig, err := rawSig.validate()
		if err != nil {
			return nil, fmt.Errorf("signal %d (%q): %w", i, rawSig.ID, err)
		}
		if seen[sig.ID] {
			return nil, fmt.Errorf("duplicate signal id %q", sig.ID)
		}
		seen[sig.ID] = true
		out = append(out, sig)
	}
	return out, nil
}

// validateNodes checks each node and refuses a duplicate name or id or a
// bus runtime, which a node type may carry but a scenario node may not. A
// node without an id takes its name as id.
func validateNodes(raw []rawNode) ([]schema.Node, error) {
	var out []schema.Node
	names := make(map[string]bool, len(raw))
	ids := make(map[string]bool, len(raw))
	for i, rn := range raw {
		node, err := rn.validate()
		if err != nil {
			return nil, fmt.Errorf("node %d (%q): %w", i, rn.Name, err)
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

// validateLinks checks each link against the nodes. A wired interface is one
// end of one cable, and an addressed wired interface needs that cable: its
// address has nowhere else to exist.
func validateLinks(raw []rawLink, byName map[string]schema.Node) ([]schema.Link, error) {
	var out []schema.Link
	cabled := map[schema.Endpoint]int{}
	for i, rl := range raw {
		link, err := rl.validate(byName)
		if err != nil {
			return nil, fmt.Errorf("link %d: %w", i, err)
		}
		if !link.Wireless {
			for _, e := range []schema.Endpoint{link.A, link.B} {
				if prev, dup := cabled[e]; dup {
					return nil, fmt.Errorf("link %d: interface %s.%s already terminates link %d; a wired interface takes one cable", i, e.Node, e.Iface, prev)
				}
				cabled[e] = i
			}
		}
		out = append(out, link)
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		n := byName[name]
		for _, iface := range n.Interfaces {
			if _, ok := cabled[schema.Endpoint{Node: n.Name, Iface: iface.Name}]; !ok && !iface.Wireless() && iface.Address != "" {
				return nil, fmt.Errorf("node %q interface %q has address %s but no link: a wired interface exists only as the end of a cable", n.Name, iface.Name, iface.Address)
			}
		}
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

// validateCrossRefs checks the rules spanning nodes: unique MACs and name
// targets. CANopen bus references wait for DeployProblems, so a save
// accepts a half-wired binding.
func validateCrossRefs(sc *schema.Scenario) error {
	if err := checkUniqueMACs(sc.Nodes); err != nil {
		return err
	}
	return validateNameTargets(sc.Nodes)
}

// busLayoutFromRaw converts the buses' canvas positions; nil when none is
// authored.
func busLayoutFromRaw(raw map[string]rawBusLayout) map[string]schema.BusLayout {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]schema.BusLayout, len(raw))
	for name, rl := range raw {
		out[name] = schema.BusLayout(rl)
	}
	return out
}

// layoutFromRaw converts the canvas layout; nil when none is authored.
func layoutFromRaw(raw map[string]rawNodeLayout) map[string]schema.NodeLayout {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]schema.NodeLayout, len(raw))
	for name, rl := range raw {
		ifaces := make([]schema.InterfaceLayout, len(rl.Interfaces))
		for i, il := range rl.Interfaces {
			ifaces[i] = schema.InterfaceLayout(il)
		}
		out[name] = schema.NodeLayout{X: rl.X, Y: rl.Y, Interfaces: ifaces}
	}
	return out
}

// validateAnnotations checks each canvas annotation; an arrow anchor must
// name a node of byName.
func validateAnnotations(raw []rawAnnotation, byName map[string]schema.Node) ([]schema.Annotation, error) {
	var out []schema.Annotation
	for i, ra := range raw {
		a, err := ra.validate(byName)
		if err != nil {
			return nil, fmt.Errorf("annotation %d: %w", i, err)
		}
		out = append(out, a)
	}
	return out, nil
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

// validate checks a signal's id and returns it as a schema.Signal.
func (rs rawSignal) validate() (schema.Signal, error) {
	if rs.ID == "" {
		return schema.Signal{}, errors.New("id is required")
	}

	return schema.Signal{ID: rs.ID}, nil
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

// checkUniqueMACs refuses two interfaces of the scenario with the same MAC,
// authored or derived: on one layer-2 segment they would take each other's
// frames, and two vm interfaces would share a DHCP reservation.
func checkUniqueMACs(nodes []schema.Node) error {
	owner := map[string]string{}
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			mac := strings.ToLower(n.EffectiveMAC(i))
			if mac == "" {
				continue
			}
			who := n.Name + "." + i.Name
			if prev, dup := owner[mac]; dup {
				return fmt.Errorf("interfaces %s and %s have the same MAC %s; give one of them its own mac", prev, who, mac)
			}
			owner[mac] = who
		}
	}
	return nil
}
