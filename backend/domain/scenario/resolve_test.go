package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// kaliType returns a loader that serves a "kali" image node type.
func kaliType(t *testing.T) typeLoader {
	t.Helper()
	return func(id string) (rawNode, bool, error) {
		if id != "kali" {
			return rawNode{}, false, nil
		}
		rn, err := decodeNodeType([]byte(
			"runtime: image\n" +
				"image: {packages: {base: kalilinux/kali-rolling:latest, apt: [nmap]}}\n" +
				"env: [LOG=info]\n" +
				"ui: {icon: terminal, label: Kali}\n"))
		return rn, true, err
	}
}

// TestResolveTypesMerges checks resolveTypes overlays each instance on its type.
func TestResolveTypesMerges(t *testing.T) {
	raw, err := decodeScenario([]byte(`
id: s
nodes:
  - name: attacker1
    type: kali
    env: [TARGET=10.0.0.5, LOG=debug]
`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resolved, err := raw.resolveTypes(kaliType(t))
	if err != nil {
		t.Fatalf("resolveTypes: %v", err)
	}
	sc, err := resolved.validate()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	n := sc.Nodes[0]
	if n.Name != "attacker1" || n.Runtime != schema.RuntimeImage {
		t.Fatalf("identity/runtime wrong: %+v", n)
	}
	if n.Image == nil || n.Image.Packages == nil || n.Image.Packages.Base != "kalilinux/kali-rolling:latest" {
		t.Fatalf("image not inherited from type: %+v", n.Image)
	}
	// env is merged by key: the type's LOG is overridden, TARGET added.
	env := map[string]string{}
	for _, e := range n.Env {
		k, _, _ := strings.Cut(e, "=")
		env[k] = e
	}
	if env["LOG"] != "LOG=debug" || env["TARGET"] != "TARGET=10.0.0.5" {
		t.Fatalf("env merge wrong: %v", n.Env)
	}
	if n.UI == nil || n.UI.Icon != "terminal" || n.UI.Label != "Kali" {
		t.Fatalf("ui not inherited from type: %+v", n.UI)
	}
}

// customType returns a loader serving a custom node type with a default bind,
// volume path and published port.
func customType(t *testing.T) typeLoader {
	t.Helper()
	return func(id string) (rawNode, bool, error) {
		if id != "c2" {
			return rawNode{}, false, nil
		}
		rn, err := decodeNodeType([]byte(
			"image: {ref: heracles/c2:latest}\n" +
				"binds: [\"/opt/c2-plugin:/opt/plugin:ro\"]\n" +
				"published_ports: [\"9999:9999\"]\n"))
		return rn, true, err
	}
}

// TestResolveTypesInheritsHostAccess checks an instance with no host-access
// fields of its own inherits the type's binds/published_ports.
func TestResolveTypesInheritsHostAccess(t *testing.T) {
	raw, err := decodeScenario([]byte(`
id: s
nodes:
  - name: c2-1
    type: c2
`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resolved, err := raw.resolveTypes(customType(t))
	if err != nil {
		t.Fatalf("resolveTypes: %v", err)
	}
	sc, err := resolved.validate()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	n := sc.Nodes[0]
	if len(n.Binds) != 1 || n.Binds[0] != "/opt/c2-plugin:/opt/plugin:ro" {
		t.Fatalf("binds not inherited from type: %v", n.Binds)
	}
	if len(n.PublishedPorts) != 1 || n.PublishedPorts[0] != "9999:9999" {
		t.Fatalf("published_ports not inherited from type: %v", n.PublishedPorts)
	}
}

// TestResolveTypesOverridesHostAccess checks an instance that sets its own
// binds/published_ports replaces the type's wholesale, the same
// override rule cmd/protocols already follow.
func TestResolveTypesOverridesHostAccess(t *testing.T) {
	raw, err := decodeScenario([]byte(`
id: s
nodes:
  - name: c2-1
    type: c2
    binds: ["/home/dev/plugin:/opt/plugin"]
    published_ports: ["8443:8443"]
`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resolved, err := raw.resolveTypes(customType(t))
	if err != nil {
		t.Fatalf("resolveTypes: %v", err)
	}
	sc, err := resolved.validate()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	n := sc.Nodes[0]
	if len(n.Binds) != 1 || n.Binds[0] != "/home/dev/plugin:/opt/plugin" {
		t.Fatalf("binds not overridden by instance: %v", n.Binds)
	}
	if len(n.PublishedPorts) != 1 || n.PublishedPorts[0] != "8443:8443" {
		t.Fatalf("published_ports not overridden by instance: %v", n.PublishedPorts)
	}
	// image was not set on the instance, so it stays inherited.
	if n.Image == nil || n.Image.Ref != "heracles/c2:latest" {
		t.Fatalf("image should stay inherited when instance omits it: %+v", n.Image)
	}
}

// networkType returns a loader that serves a "switch" network node type
// carrying a default network_device block and category.
func networkType(t *testing.T) typeLoader {
	t.Helper()
	return func(id string) (rawNode, bool, error) {
		if id != "switch" {
			return rawNode{}, false, nil
		}
		rn, err := decodeNodeType([]byte(
			"runtime: network\n" +
				"image: {packages: {base: debian:12-slim, apt: [iproute2]}}\n" +
				"category: layer2\n" +
				"network_device: {stp: true}\n"))
		return rn, true, err
	}
}

// TestResolveTypesOverridesNetworkDeviceAndCategory checks an instance's own
// network_device and category replace the type's.
func TestResolveTypesOverridesNetworkDeviceAndCategory(t *testing.T) {
	raw, err := decodeScenario([]byte(`
id: s
nodes:
  - name: sw1
    type: switch
    category: distribution
    network_device: {stp: false, mirrors: [{from: eth1, to: eth2}]}
`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resolved, err := raw.resolveTypes(networkType(t))
	if err != nil {
		t.Fatalf("resolveTypes: %v", err)
	}
	sc, err := resolved.validate()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	n := sc.Nodes[0]
	if n.Category != "distribution" {
		t.Fatalf("category not overridden by instance: %q", n.Category)
	}
	if n.NetworkDevice == nil || n.NetworkDevice.STP {
		t.Fatalf("network_device not overridden by instance: %+v", n.NetworkDevice)
	}
	if len(n.NetworkDevice.Mirrors) != 1 || n.NetworkDevice.Mirrors[0].From != "eth1" {
		t.Fatalf("network_device override missing mirror: %+v", n.NetworkDevice)
	}
}

// TestResolveTypesInheritsNetworkDeviceAndCategory checks an instance with no
// network_device/category of its own inherits the type's.
func TestResolveTypesInheritsNetworkDeviceAndCategory(t *testing.T) {
	raw, err := decodeScenario([]byte(`
id: s
nodes:
  - name: sw1
    type: switch
`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resolved, err := raw.resolveTypes(networkType(t))
	if err != nil {
		t.Fatalf("resolveTypes: %v", err)
	}
	sc, err := resolved.validate()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	n := sc.Nodes[0]
	if n.Category != "layer2" {
		t.Fatalf("category not inherited from type: %q", n.Category)
	}
	if n.NetworkDevice == nil || !n.NetworkDevice.STP {
		t.Fatalf("network_device not inherited from type: %+v", n.NetworkDevice)
	}
}

// hardwareType returns a loader that serves a "real-nic" hardware node type
// attaching a default logical port.
func hardwareType(t *testing.T) typeLoader {
	t.Helper()
	return func(id string) (rawNode, bool, error) {
		if id != "real-nic" {
			return rawNode{}, false, nil
		}
		rn, err := decodeNodeType([]byte(
			"runtime: hardware\n" +
				"hardware: {kind: ethernet, port: uplink-a}\n"))
		return rn, true, err
	}
}

// TestResolveTypesInheritsHardware checks an instance with no hardware block
// of its own inherits the type's.
func TestResolveTypesInheritsHardware(t *testing.T) {
	raw, err := decodeScenario([]byte(`
id: s
nodes:
  - name: nic1
    type: real-nic
`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resolved, err := raw.resolveTypes(hardwareType(t))
	if err != nil {
		t.Fatalf("resolveTypes: %v", err)
	}
	sc, err := resolved.validate()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	n := sc.Nodes[0]
	if n.Hardware == nil || n.Hardware.Port != "uplink-a" {
		t.Fatalf("hardware not inherited from type: %+v", n.Hardware)
	}
}

// TestResolveTypesOverridesHardware checks an instance's own hardware block
// replaces the type's wholesale.
func TestResolveTypesOverridesHardware(t *testing.T) {
	raw, err := decodeScenario([]byte(`
id: s
nodes:
  - name: nic1
    type: real-nic
    hardware: {kind: ethernet, port: my-port}
`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resolved, err := raw.resolveTypes(hardwareType(t))
	if err != nil {
		t.Fatalf("resolveTypes: %v", err)
	}
	sc, err := resolved.validate()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	n := sc.Nodes[0]
	if n.Hardware == nil || n.Hardware.Port != "my-port" {
		t.Fatalf("hardware not overridden by instance: %+v", n.Hardware)
	}
}

// TestResolveTypesRejectsInstanceUI checks a scenario node declaring its own
// ui block is refused: icon, label and description belong to its type.
func TestResolveTypesRejectsInstanceUI(t *testing.T) {
	raw, err := decodeScenario([]byte(`
id: s
nodes:
  - name: attacker1
    type: kali
    ui: {icon: skull, label: "Renamed Attacker"}
`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, err := raw.resolveTypes(kaliType(t)); err == nil || !strings.Contains(err.Error(), "ui belongs to its node type") {
		t.Fatalf("resolveTypes = %v, want the instance ui refused", err)
	}
}

// TestResolveTypesUnknown checks a reference to an unknown type is an error.
func TestResolveTypesUnknown(t *testing.T) {
	raw, _ := decodeScenario([]byte("id: s\nnodes:\n  - {name: a, type: ghost}\n"))
	notFound := func(string) (rawNode, bool, error) { return rawNode{}, false, nil }
	if _, err := raw.resolveTypes(notFound); err == nil {
		t.Fatal("expected an error for an unknown type")
	}
}

// TestResolveTypesRejectsNested checks a type that references another type is
// rejected.
func TestResolveTypesRejectsNested(t *testing.T) {
	raw, _ := decodeScenario([]byte("id: s\nnodes:\n  - {name: a, type: chained}\n"))
	nested := func(string) (rawNode, bool, error) {
		return rawNode{Type: "other", Runtime: "image"}, true, nil
	}
	if _, err := raw.resolveTypes(nested); err == nil {
		t.Fatal("expected an error for a type that references another type")
	}
}

// TestResolveTypesInstanceCanClearAList checks an explicit empty list clears
// a list the type declares, while an omitted key inherits it.
func TestResolveTypesInstanceCanClearAList(t *testing.T) {
	raw, err := decodeScenario([]byte(`
id: s
nodes:
  - name: c2-1
    type: c2
    published_ports: []
`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	resolved, err := raw.resolveTypes(customType(t))
	if err != nil {
		t.Fatalf("resolveTypes: %v", err)
	}
	sc, err := resolved.validate()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	n := sc.Nodes[0]
	if len(n.PublishedPorts) != 0 {
		t.Fatalf("published_ports = %v, want the type's list cleared by the instance", n.PublishedPorts)
	}
	// binds was omitted, not cleared, so it still comes from the type.
	if len(n.Binds) != 1 {
		t.Fatalf("binds = %v, want the type's list still inherited", n.Binds)
	}
}
