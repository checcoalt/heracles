package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestInterfaceValidate checks one interface's own rules: a kernel-valid name
// outside the reserved prefixes and the vm launcher's link names, a CIDR address, a unicast MAC, and no radio
// on a vm.
func TestInterfaceValidate(t *testing.T) {
	ok := rawInterface{Name: "eth1", Address: "10.0.0.1/24", MAC: "02:00:00:00:00:01"}
	iface, err := ok.validate(schema.RuntimeImage)
	if err != nil || iface != (schema.Interface{Name: "eth1", Address: "10.0.0.1/24", MAC: "02:00:00:00:00:01"}) {
		t.Fatalf("valid interface = %+v, %v", iface, err)
	}
	// The vm launcher's names are reserved only on a vm, and only with a number after them
	for _, tc := range []struct {
		name    string
		runtime schema.Runtime
	}{{"vmbr0", schema.RuntimeImage}, {"vmtap1", schema.RuntimeNetwork}, {"vmbr", schema.RuntimeVM}, {"vmtap1a", schema.RuntimeVM}} {
		if _, err := (rawInterface{Name: tc.name}).validate(tc.runtime); err != nil {
			t.Errorf("%q on %s: %v", tc.name, tc.runtime, err)
		}
	}
	radio := &rawRadio{Role: "station", SSID: "net", FrequencyMHz: 2412}
	if got, err := (rawInterface{Name: "wlan0", Radio: radio}).validate(schema.RuntimeImage); err != nil || !got.Wireless() {
		t.Fatalf("wireless interface = %+v, %v", got, err)
	}
	for _, tc := range []struct {
		iface   rawInterface
		runtime schema.Runtime
		want    string
	}{
		{rawInterface{}, schema.RuntimeImage, "name is required"},
		{rawInterface{Name: "../x"}, schema.RuntimeImage, "name"},
		{rawInterface{Name: "a-name-longer-than-15"}, schema.RuntimeImage, "name"},
		{rawInterface{Name: "vrrp4-1"}, schema.RuntimeNetwork, "reserved for the VRRP"},
		{rawInterface{Name: "htx-1"}, schema.RuntimeImage, "reserved for the taps"},
		{rawInterface{Name: "vmbr0"}, schema.RuntimeVM, "reserved for the vm launcher"},
		{rawInterface{Name: "vmtap12"}, schema.RuntimeVM, "reserved for the vm launcher"},
		{rawInterface{Name: "eth1", Address: "10.0.0.1"}, schema.RuntimeImage, "not an IPv4 address with its prefix"},
		{rawInterface{Name: "eth1", Address: "fd00::1/64"}, schema.RuntimeImage, "not an IPv4 address with its prefix"},
		{rawInterface{Name: "eth1", MAC: "02-00-00-00-00-01"}, schema.RuntimeImage, "colon-hex"},
		{rawInterface{Name: "eth1", MAC: "01:00:5e:00:00:01"}, schema.RuntimeImage, "multicast"},
		{rawInterface{Name: "wlan0", Radio: radio}, schema.RuntimeVM, "vm guest"},
		{rawInterface{Name: "wlan0", Radio: &rawRadio{Role: "bogus"}}, schema.RuntimeImage, "radio: unknown role"},
	} {
		if _, err := tc.iface.validate(tc.runtime); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v on %s: err = %v, want %q", tc.iface, tc.runtime, err, tc.want)
		}
	}
}

// TestValidateInterfacesAndGateway checks a node's interface list (unique
// names) and its gateway, which must lie in one interface's subnet and is
// refused on a proxy.
func TestValidateInterfacesAndGateway(t *testing.T) {
	two := []rawInterface{{Name: "eth1", Address: "10.0.0.2/24"}, {Name: "eth2"}}
	node := schema.Node{Name: "n", Runtime: schema.RuntimeImage}
	if err := (rawNode{Name: "n", Interfaces: two, Gateway: "10.0.0.1"}).validateInterfaces(&node); err != nil {
		t.Fatalf("valid node: %v", err)
	}
	if node.Gateway != "10.0.0.1" || len(node.Interfaces) != 2 {
		t.Fatalf("node = %+v", node)
	}
	for _, tc := range []struct {
		raw     rawNode
		runtime schema.Runtime
		want    string
	}{
		{rawNode{Name: "n", Interfaces: []rawInterface{{Name: "eth1"}, {Name: "eth1"}}}, schema.RuntimeImage, "duplicate interface name"},
		{rawNode{Name: "n", Interfaces: two, Gateway: "10.9.0.1"}, schema.RuntimeImage, "outside the subnet"},
		{rawNode{Name: "n", Interfaces: two, Gateway: "not-an-ip"}, schema.RuntimeImage, "not an IPv4 address"},
		{rawNode{Name: "n", Interfaces: two, Gateway: "fd00::1"}, schema.RuntimeImage, "not an IPv4 address"},
		{rawNode{Name: "n", Interfaces: two, Gateway: "10.0.0.1"}, schema.RuntimeProxy, "takes no gateway"},
		{rawNode{Name: "n", Gateway: "10.0.0.1"}, schema.RuntimeImage, "outside the subnet"},
	} {
		n := schema.Node{Name: "n", Runtime: tc.runtime}
		if err := tc.raw.validateInterfaces(&n); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: err = %v, want %q", tc.raw, err, tc.want)
		}
	}
}

// TestValidateLinksInterfaceRules checks the rules spanning interfaces and
// links: a wired interface takes at most one cable, a link names declared
// interfaces, and two interfaces never share a MAC.
func TestValidateLinksInterfaceRules(t *testing.T) {
	const head = `
id: s
nodes:
  - {name: a, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}, {name: eth2, address: 10.0.1.1/24}]}
  - {name: b, image: img, interfaces: [{name: eth1, address: 10.0.0.2/24}, {name: eth2, address: 10.0.1.2/24}]}
`
	for name, tc := range map[string]struct{ yaml, want string }{
		"one cable per wired interface": {head + `
links:
  - endpoints: [{node: a, iface: eth2}, {node: b, iface: eth2}]
  - endpoints: [{node: a, iface: eth1}, {node: b, iface: eth1}]
  - endpoints: [{node: b, iface: eth1}, {node: a, iface: eth1}]
`, "already terminates link 1"},
		"undeclared interface": {head + `
links:
  - endpoints: [{node: a, iface: eth9}, {node: b, iface: eth1}]
`, "declares no interface"},
		"duplicate mac": {`
id: s
nodes:
  - {name: a, image: img, interfaces: [{name: eth1, mac: "02:aa:bb:cc:dd:ee"}]}
  - {name: b, image: img, interfaces: [{name: eth1, mac: "02:AA:BB:CC:DD:EE"}]}
`, "have the same MAC"},
	} {
		if _, err := Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// TestUncabledInterfaceRoundTrip checks an interface keeps its address, MAC
// and gateway with no link on it, or with no link in the scenario at all, and
// survives being encoded and parsed again.
func TestUncabledInterfaceRoundTrip(t *testing.T) {
	const nodes = `
id: s
nodes:
  - {name: a, image: img, gateway: 10.0.1.254, interfaces: [{name: eth1, address: 10.0.0.1/24}, {name: eth2, address: 10.0.1.1/24, mac: "02:aa:bb:cc:dd:ee"}]}
  - {name: b, image: img, interfaces: [{name: eth1, address: 10.0.0.2/24}]}
`
	for name, yaml := range map[string]string{
		"one interface uncabled": nodes + "links:\n  - endpoints: [{node: a, iface: eth1}, {node: b, iface: eth1}]\n",
		"no link at all":         nodes,
	} {
		t.Run(name, func(t *testing.T) {
			sc, err := Parse([]byte(yaml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			d, err := DecodeDescriptor([]byte(yaml), nil)
			if err != nil {
				t.Fatalf("DecodeDescriptor: %v", err)
			}
			d.SetTopology(sc.Topology())
			data, err := d.Marshal()
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			again, err := Parse(data)
			if err != nil {
				t.Fatalf("Parse of the encoded scenario: %v", err)
			}
			for _, got := range []*schema.Scenario{sc, again} {
				want := schema.Interface{Name: "eth2", Address: "10.0.1.1/24", MAC: "02:aa:bb:cc:dd:ee"}
				if iface, _ := got.Nodes[0].Interface("eth2"); iface != want || got.Nodes[0].Gateway != "10.0.1.254" {
					t.Errorf("a = %+v, want eth2 %+v and its gateway kept", got.Nodes[0], want)
				}
			}
			if problems := DeployProblems(sc, nil); len(problems) != 0 {
				t.Errorf("DeployProblems = %v, want none", problems)
			}
		})
	}
}
