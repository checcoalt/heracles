package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// canNodes are nodes a, b and c, each with a CAN interface can0, and a's eth1
// and can1 beside it.
const canNodes = `
nodes:
  - {name: a, image: img, interfaces: [{name: eth1}, {name: can0, can: true}, {name: can1, can: true}]}
  - {name: b, image: img, interfaces: [{name: can0, can: true}]}
  - {name: c, image: img, interfaces: [{name: can0, can: true}]}
`

// TestCANBusRoundTrips checks a bus, its members each by node and interface and
// its bitrate, is read as authored and written back the same, a default bitrate
// left out.
func TestCANBusRoundTrips(t *testing.T) {
	sc, err := Parse([]byte(canNodes + `
buses:
  - {name: canbus-01, members: [{node: b, iface: can0}, {node: a, iface: can1}], bitrate: 125000}
  - {name: canbus-02, members: [{node: a, iface: can0}, {node: c, iface: can0}]}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []schema.Bus{
		{Name: "canbus-01", Members: []schema.Endpoint{{Node: "b", Iface: "can0"}, {Node: "a", Iface: "can1"}}, Bitrate: 125000},
		{Name: "canbus-02", Members: []schema.Endpoint{{Node: "a", Iface: "can0"}, {Node: "c", Iface: "can0"}}},
	}
	if !reflect.DeepEqual(sc.Buses, want) {
		t.Fatalf("Buses = %+v, want %+v", sc.Buses, want)
	}
	if got := refusal(DeployProblems(sc, nil)); got != nil {
		t.Fatalf("DeployProblems = %v, want none", got)
	}

	d := NewDescriptor("s")
	d.SetTopology(sc.Topology)
	out, err := d.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if again, err := Parse(out); err != nil || !reflect.DeepEqual(again.Buses, want) || strings.Count(string(out), "bitrate") != 1 {
		t.Fatalf("written back as %+v, %v:\n%s", again, err, out)
	}
}

// TestCANBusRefusals checks what no bus can be is refused when it is read: one
// without a name, a member that names no interface a node declares, a node twice
// and a bitrate classic CAN does not run at.
func TestCANBusRefusals(t *testing.T) {
	for name, tc := range map[string]struct{ bus, want string }{
		"no name":          {`{members: [{node: a, iface: can0}]}`, "a bus needs a name"},
		"unknown node":     {`{name: x, members: [{node: ghost, iface: can0}]}`, `member 0: unknown node "ghost"`},
		"no interface":     {`{name: x, members: [{node: a}]}`, "member 0: iface is required"},
		"interface absent": {`{name: x, members: [{node: a, iface: can0}, {node: b, iface: can7}]}`, `member 1: node "b" declares no interface named "can7"`},
		"node twice":       {`{name: x, members: [{node: a, iface: can0}, {node: a, iface: can1}]}`, `duplicate bus member "a"`},
		"bitrate below":    {`{name: x, bitrate: -1}`, "bitrate must be between 1 and 1000000"},
		"bitrate above":    {`{name: x, bitrate: 1000001}`, "bitrate must be between 1 and 1000000"},
		"a kind":           {`{name: x, kind: can}`, "field kind not found"},
	} {
		if _, err := Parse([]byte(canNodes + "buses:\n  - " + tc.bus + "\n")); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Parse = %v, want %q", name, err, tc.want)
		}
	}
	for _, bitrate := range []string{"1", "1000000"} {
		if _, err := Parse([]byte(canNodes + "buses: [{name: x, bitrate: " + bitrate + "}]\n")); err != nil {
			t.Errorf("bitrate %s: %v", bitrate, err)
		}
	}
}

// TestCANInterfaceOnlyInAContainer checks every runtime that runs its own software
// in its container takes a CAN interface, and a vm and a hardware node do not.
func TestCANInterfaceOnlyInAContainer(t *testing.T) {
	for _, rt := range schema.NodeRuntimes() {
		got, err := rawInterface{Name: "can0", CAN: true}.validate(rt)
		if rt == schema.RuntimeVM || rt == schema.RuntimeHardware {
			if err == nil || !strings.Contains(err.Error(), "cannot use a CAN interface") {
				t.Errorf("%s: err = %v, want the CAN interface refused", rt, err)
			}
		} else if err != nil || !got.CAN || got.Wired() || got.Wireless() {
			t.Errorf("%s: %+v, %v, want a CAN interface", rt, got, err)
		}
	}
}
