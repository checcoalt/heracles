package deployment

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestParseHostIgnoresUnusablePeer checks a peer address that is empty,
// malformed, or IPv6 is treated as "no peer" rather than failing the whole
// resolution: the peer is only an address to avoid, not a requirement.
func TestParseHostIgnoresUnusablePeer(t *testing.T) {
	for _, peer := range []string{"", "garbage", "2001:db8::2/64"} {
		if _, ok := parseHost(peer); ok {
			t.Errorf("parseHost(%q) reported a usable host", peer)
		}
	}
}

// TestVMInterfacesRejectsUnaddressedLink checks a link endpoint on the vm with
// no address fails the spec: the guest gets its address by DHCP from the
// reservation, so an unaddressed interface has nothing to reserve.
func TestVMInterfacesRejectsUnaddressedLink(t *testing.T) {
	node, nodes, links := vmTopology("win1", wire{"eth0", "", "sw1", ""})
	_, err := compileVMSpec(node, nodes, links)
	if err == nil {
		t.Fatal("expected an error for an unaddressed vm interface")
	}
	if !strings.Contains(err.Error(), "eth0") {
		t.Errorf("error = %v, want it to name the interface", err)
	}
}

// TestVMInterfacesRejectsBadAddress checks an addressed interface whose
// address cannot yield a dnsmasq host fails, naming the interface.
func TestVMInterfacesRejectsBadAddress(t *testing.T) {
	node, nodes, links := vmTopology("win1", wire{"eth0", "10.0.0.1/31", "sw1", ""})
	_, err := compileVMSpec(node, nodes, links)
	if err == nil {
		t.Fatal("expected an error for a subnet with no room for a host address")
	}
	if !strings.Contains(err.Error(), "eth0") {
		t.Errorf("error = %v, want it to name the interface", err)
	}
}

// TestVMInterfacesRejectsNoAddress checks a vm node with no addressed wired
// interface fails, saying so: it would boot with no network at all.
func TestVMInterfacesRejectsNoAddress(t *testing.T) {
	bare := vmNode("win1")
	unaddressed := vmNode("win1")
	unaddressed.Interfaces = []schema.Interface{{Name: "eth1"}}
	for name, node := range map[string]schema.Node{"no interface": bare, "an unaddressed one": unaddressed} {
		if _, err := compileVMSpec(node, []schema.Node{node}, nil); err == nil || !strings.Contains(err.Error(), "no wired interface with an address") {
			t.Errorf("%s: err = %v, want one naming the missing address", name, err)
		}
	}
}

// TestEndpointForMatchesEitherEnd checks a link is read from whichever end
// names the node, and is skipped when neither does.
func TestEndpointForMatchesEitherEnd(t *testing.T) {
	l := schema.Link{A: schema.Endpoint{Node: "a", Iface: "eth0"}, B: schema.Endpoint{Node: "b", Iface: "eth1"}}
	local, peer, ok := endpointFor("b", l)
	if !ok || local.Iface != "eth1" || peer.Iface != "eth0" {
		t.Fatalf("endpointFor(b) = %+v, %+v, %v", local, peer, ok)
	}
	if _, _, ok := endpointFor("c", l); ok {
		t.Fatal("endpointFor matched a node on neither end")
	}
}

// TestImagePlanRejectsEmptySource checks an image source carrying no ref, no
// build, and no packages is rejected rather than resolving to an empty image
// ref the daemon would fail on obscurely.
func TestImagePlanRejectsEmptySource(t *testing.T) {
	node := schema.Node{Name: "plc1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{}}
	if _, _, err := testManager(&fakeDeployer{}).imagePlan(node); err == nil {
		t.Fatal("expected an error for an image source with nothing set")
	}
}

// TestCompileSpecPlantScriptMissing checks a plant whose authored script is not
// on disk fails compilation, rather than producing a spec whose plant runs no
// physics at all.
func TestCompileSpecPlantScriptMissing(t *testing.T) {
	node := schema.Node{
		Name:    "tank",
		Runtime: schema.RuntimePlant,
		Plant:   &schema.Plant{Script: "absent.py", Sensors: []string{"level"}},
	}
	if _, err := compileSpec(node, nil, t.TempDir(), testManagerConfig()); err == nil {
		t.Fatal("expected an error for a plant script that cannot be read")
	}
}
