package capture

import (
	"reflect"
	"testing"
	"time"

	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/packetcap"
	"heracles/backend/schema"
)

// The packetcap adapter's client is the Opener the composition root wires.
var _ Opener = packetcap.Client{}

// wire returns the wired link between node a's aIface and node b's bIface.
func wire(a, aIface, b, bIface string) schema.Link {
	return schema.Link{A: schema.Endpoint{Node: a, Iface: aIface}, B: schema.Endpoint{Node: b, Iface: bIface}}
}

// conditioned returns l with its directions conditioned as aToB and bToA.
func conditioned(l schema.Link, aToB, bToA schema.Conditioning) schema.Link {
	l.AToB, l.BToA = aToB, bToA
	return l
}

// TestTargets checks which endpoints Targets yields, in which order, and
// which of them name a tap.
func TestTargets(t *testing.T) {
	netns := map[string]string{"plc": "/ns/plc", "sw": "/ns/sw", "ap": "/ns/ap", "sta": "/ns/sta"}
	delay := schema.Conditioning{Delay: time.Millisecond}
	loss := schema.Conditioning{LossPercent: 5}
	wireless := wire("ap", "wlan0", "sta", "wlan0")
	wireless.Wireless = true

	cases := []struct {
		name  string
		links []schema.Link
		netns map[string]string
		want  []Target
	}{
		{"no links give nil", nil, netns, nil},
		{"wired link yields endpoint A then B", []schema.Link{wire("plc", "eth0", "sw", "p1")}, netns, []Target{
			{Node: "plc", Iface: "eth0", Netns: "/ns/plc"},
			{Node: "sw", Iface: "p1", Netns: "/ns/sw"},
		}},
		{"links keep their order", []schema.Link{wire("sw", "p2", "sta", "eth0"), wire("plc", "eth0", "sw", "p1")}, netns, []Target{
			{Node: "sw", Iface: "p2", Netns: "/ns/sw"},
			{Node: "sta", Iface: "eth0", Netns: "/ns/sta"},
			{Node: "plc", Iface: "eth0", Netns: "/ns/plc"},
			{Node: "sw", Iface: "p1", Netns: "/ns/sw"},
		}},
		{"wireless link yields nothing", []schema.Link{wireless}, netns, nil},
		{"endpoint without namespace is left out", []schema.Link{wire("gone", "eth0", "sw", "p2")}, netns, []Target{
			{Node: "sw", Iface: "p2", Netns: "/ns/sw"},
		}},
		{"no namespaces yield nothing", []schema.Link{wire("plc", "eth0", "sw", "p1")}, nil, nil},
		{"empty namespace path still counts", []schema.Link{wire("plc", "eth0", "sw", "p1")}, map[string]string{"plc": ""}, []Target{
			{Node: "plc", Iface: "eth0"},
		}},
		{"conditioned A to B names A's tap only", []schema.Link{conditioned(wire("plc", "eth0", "sw", "p1"), delay, schema.Conditioning{})}, netns, []Target{
			{Node: "plc", Iface: "eth0", Netns: "/ns/plc", Tap: netlink.TapName("eth0")},
			{Node: "sw", Iface: "p1", Netns: "/ns/sw"},
		}},
		{"conditioned B to A names B's tap only", []schema.Link{conditioned(wire("plc", "eth0", "sw", "p1"), schema.Conditioning{}, loss)}, netns, []Target{
			{Node: "plc", Iface: "eth0", Netns: "/ns/plc"},
			{Node: "sw", Iface: "p1", Netns: "/ns/sw", Tap: netlink.TapName("p1")},
		}},
		{"both directions conditioned name both taps", []schema.Link{conditioned(wire("plc", "eth0", "sw", "p1"), delay, loss)}, netns, []Target{
			{Node: "plc", Iface: "eth0", Netns: "/ns/plc", Tap: netlink.TapName("eth0")},
			{Node: "sw", Iface: "p1", Netns: "/ns/sw", Tap: netlink.TapName("p1")},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Targets(tc.links, tc.netns); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Targets = %+v, want %+v", got, tc.want)
			}
		})
	}
}
