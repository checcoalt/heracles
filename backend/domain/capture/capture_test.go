package capture

import (
	"slices"
	"testing"

	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/packetcap"
	"heracles/backend/schema"
)

// The packetcap adapter's client is the Opener the composition root wires.
var _ Opener = packetcap.Client{}

// TestTargets checks both ends of a link are captured, A first, each in its node's
// namespace and with its interface's tap.
func TestTargets(t *testing.T) {
	link := schema.Link{A: schema.Endpoint{Node: "plc", Iface: "eth0"}, B: schema.Endpoint{Node: "sw", Iface: "p1"}}
	want := []Target{
		{Node: "plc", Iface: "eth0", Netns: "/ns/plc", Tap: netlink.TapName("eth0")},
		{Node: "sw", Iface: "p1", Netns: "/ns/sw", Tap: netlink.TapName("p1")},
	}
	if got := Targets(link, map[string]string{"plc": "/ns/plc", "sw": "/ns/sw", "ap": "/ns/ap"}); !slices.Equal(got, want) {
		t.Fatalf("Targets = %+v, want %+v", got, want)
	}
}
