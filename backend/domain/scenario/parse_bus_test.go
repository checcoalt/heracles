package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestParseCanopenBinding checks a canopen binding naming its CAN bus parses,
// including hex-index SDO addresses.
func TestParseCanopenBinding(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
  - name: plc
    runtime: controller
    controller: {script: c.py, step: 10ms}
    protocols:
      - protocol: canopen
        role: slave
        config: {bus: canbus-01}
        signals: {level: "sdo:0x2000", setpoint: "sdo:8193"}
  - name: hmi
    image: img
buses:
  - {name: canbus-01, kind: can, members: [plc, hmi]}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(sc.Nodes[0].Protocols) != 1 {
		t.Fatalf("got %d bindings, want 1", len(sc.Nodes[0].Protocols))
	}
	b := sc.Nodes[0].Protocols[0]
	if b.Protocol != "canopen" || b.Role != "slave" ||
		b.Config["bus"] != "canbus-01" || b.Signals["level"] != "sdo:0x2000" || b.Signals["setpoint"] != "sdo:8193" {
		t.Fatalf("binding mapped wrong: %+v", b)
	}
}

// TestParseCanopenMasterBinding checks a master binding, which additionally
// names the peer it polls ("target"), resolved the same way "bus" is.
func TestParseCanopenMasterBinding(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
  - name: gateway
    runtime: controller
    controller: {script: c.py, step: 10ms}
    protocols:
      - protocol: canopen
        role: master
        config: {bus: canbus-01, target: plc}
        signals: {level: "sdo:0x2000"}
  - name: plc
    image: img
buses:
  - {name: canbus-01, kind: can, members: [gateway, plc]}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	b := sc.Nodes[0].Protocols[0]
	if b.Config["target"] != "plc" {
		t.Fatalf("binding mapped wrong: %+v", b)
	}
}

// TestCanopenBindingRejectedAtDeploy checks an unknown bus, a non-member node,
// and a master missing, targeting itself or targeting outside the bus are
// saved (a binding is wired in steps) but refused at deploy.
func TestCanopenBindingRejectedAtDeploy(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "no bus in config",
			yaml: `
id: s
nodes:
  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: slave, config: {}, signals: {level: "sdo:0x2000"}}]}
  - {name: hmi, image: img}
buses:
  - {name: canbus-01, kind: can, members: [plc, hmi]}
`,
			want: `has no bus`,
		},
		{
			name: "bus does not exist",
			yaml: `
id: s
nodes:
  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: slave, config: {bus: ghost}, signals: {level: "sdo:0x2000"}}]}
  - {name: hmi, image: img}
buses:
  - {name: canbus-01, kind: can, members: [plc, hmi]}
`,
			want: `not a declared CAN bus`,
		},
		{
			name: "node not a member of the named bus",
			yaml: `
id: s
nodes:
  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: slave, config: {bus: canbus-01}, signals: {level: "sdo:0x2000"}}]}
  - {name: hmi, image: img}
  - {name: sensor, image: img}
buses:
  - {name: canbus-01, kind: can, members: [hmi, sensor]}
`,
			want: `is not a member of it`,
		},
		{
			name: "master with no target",
			yaml: `
id: s
nodes:
  - {name: gateway, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: master, config: {bus: canbus-01}, signals: {level: "sdo:0x2000"}}]}
  - {name: plc, image: img}
buses:
  - {name: canbus-01, kind: can, members: [gateway, plc]}
`,
			want: `has no target`,
		},
		{
			name: "master targeting itself",
			yaml: `
id: s
nodes:
  - {name: gateway, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: master, config: {bus: canbus-01, target: gateway}, signals: {level: "sdo:0x2000"}}]}
  - {name: plc, image: img}
buses:
  - {name: canbus-01, kind: can, members: [gateway, plc]}
`,
			want: `target is the node itself`,
		},
		{
			name: "master targeting a node outside the bus",
			yaml: `
id: s
nodes:
  - {name: gateway, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: master, config: {bus: canbus-01, target: outsider}, signals: {level: "sdo:0x2000"}}]}
  - {name: plc, image: img}
  - {name: outsider, image: img}
buses:
  - {name: canbus-01, kind: can, members: [gateway, plc]}
`,
			want: `not a member of bus`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc, err := Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse refused a half-wired canopen binding: %v", err)
			}
			err = refusal(DeployProblems(sc, libraryProtocolTypes(t)))
			if err == nil {
				t.Fatalf("DeployProblems accepted an invalid canopen binding, want an error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("DeployProblems error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestParseCANBusIsAccepted checks a well-formed CAN bus is accepted by
// Parse: domain/medium/canbus.Manager is wired into a session's lifecycle,
// so a declared CAN bus actually deploys instead of being silently dropped.
func TestParseCANBusIsAccepted(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
  - {name: plc1, image: img}
  - {name: plc2, image: img}
  - {name: plc3, image: img}
buses:
  - {name: canbus-01, kind: can, members: [plc1, plc2, plc3]}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(sc.Buses) != 1 || sc.Buses[0].Kind != schema.BusKindCAN || sc.Buses[0].Name != "canbus-01" {
		t.Fatalf("Buses = %+v, want one CAN bus named canbus-01", sc.Buses)
	}
}

// TestParseCANBusBitrate checks the can block's on-disk spelling reaches
// scenario.Bus.CAN through Parse.
func TestParseCANBusBitrate(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
  - {name: plc1, image: img}
  - {name: plc2, image: img}
buses:
  - name: canbus-01
    kind: can
    members: [plc1, plc2]
    can: {bitrate: 125000}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c := sc.Buses[0].CAN; c == nil || c.Bitrate != 125000 {
		t.Fatalf("Buses[0].CAN = %+v, want bitrate 125000", c)
	}
}

// TestParseRefusesUnknownBusKind checks a bus of a kind no medium carries
// is refused rather than silently dropped.
func TestParseRefusesUnknownBusKind(t *testing.T) {
	_, err := Parse([]byte(`
id: s
nodes:
  - {name: hmi, image: img}
  - {name: plc1, image: img}
buses:
  - {name: lin-01, kind: lin, members: [hmi, plc1]}
`))
	if err == nil || !strings.Contains(err.Error(), `unknown bus kind "lin"`) {
		t.Fatalf("Parse = %v, want the unknown bus kind refusal", err)
	}
}

// TestBusGrammarRoundTrips checks the bus grammar through rawBus.validate and
// its save path.
func TestBusGrammarRoundTrips(t *testing.T) {
	nodes := nodeSet("plc1", "plc2", "plc3")
	want := []string{"plc1", "plc2", "plc3"}

	bus, err := rawBus{Name: "canbus-01", Kind: "can", Members: want}.validate(nodes)
	if err != nil {
		t.Fatalf("rawBus.validate: %v", err)
	}
	if bus.Name != "canbus-01" {
		t.Fatalf("bus.Name = %q, want %q", bus.Name, "canbus-01")
	}
	if bus.Kind != schema.BusKindCAN {
		t.Fatalf("bus.Kind = %q, want %q", bus.Kind, schema.BusKindCAN)
	}
	if !reflect.DeepEqual(bus.Members, want) {
		t.Fatalf("bus.Members = %v, want %v", bus.Members, want)
	}

	raw := toRawBuses([]schema.Bus{bus})
	if len(raw) != 1 || raw[0].Name != "canbus-01" || raw[0].Kind != "can" || !reflect.DeepEqual(raw[0].Members, want) {
		t.Fatalf("toRawBuses = %+v, want the authored shape back", raw)
	}
}

// TestBusRequiresName checks an unnamed bus is rejected rather than
// validating with an empty Name a canopen binding could never reference.
func TestBusRequiresName(t *testing.T) {
	nodes := nodeSet("plc1", "plc2")
	_, err := rawBus{Kind: "can", Members: []string{"plc1", "plc2"}}.validate(nodes)
	if err == nil {
		t.Fatal("rawBus.validate accepted a bus with no name")
	}
}

// TestCANBusBitrateRoundTrips checks a can block validates and survives
// toRawBuses, and that a CAN bus without one has a nil CAN.
func TestCANBusBitrateRoundTrips(t *testing.T) {
	nodes := nodeSet("a", "b")
	bus, err := rawBus{Name: "canbus-01", Kind: "can", Members: []string{"a", "b"}, CAN: &rawCANBus{Bitrate: 250000}}.validate(nodes)
	if err != nil {
		t.Fatalf("rawBus.validate: %v", err)
	}
	if bus.CAN == nil || bus.CAN.Bitrate != 250000 {
		t.Fatalf("bus.CAN = %+v, want bitrate 250000", bus.CAN)
	}
	raw := toRawBuses([]schema.Bus{bus})
	if raw[0].CAN == nil || raw[0].CAN.Bitrate != 250000 {
		t.Fatalf("toRawBuses can = %+v, want bitrate 250000", raw[0].CAN)
	}

	bare, err := rawBus{Name: "canbus-01", Kind: "can", Members: []string{"a", "b"}}.validate(nodes)
	if err != nil {
		t.Fatalf("rawBus.validate without a can block: %v", err)
	}
	if bare.CAN != nil {
		t.Fatalf("bus.CAN = %+v, want nil when no can block is authored", bare.CAN)
	}
	if toRawBuses([]schema.Bus{bare})[0].CAN != nil {
		t.Fatal("toRawBuses invented a can block the scenario never authored")
	}
}

// TestCANBusBitrateValidation checks the bitrate bounds: positive, and no
// faster than classic CAN runs.
func TestCANBusBitrateValidation(t *testing.T) {
	cases := []struct {
		name    string
		bitrate int
		wantErr bool
	}{
		{"lowest", 1, false},
		{"maximum", schema.MaxCANBitrate, false},
		{"zero", 0, true},
		{"negative", -500000, true},
		{"above maximum", schema.MaxCANBitrate + 1, true},
	}
	nodes := nodeSet("a", "b")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := rawBus{Name: "canbus-01", Kind: "can", Members: []string{"a", "b"}, CAN: &rawCANBus{Bitrate: tc.bitrate}}.validate(nodes)
			if (err != nil) != tc.wantErr {
				t.Fatalf("rawBus.validate() error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

// TestCANBusReportsVMAndHardwareMembers checks a CAN bus has a deploy problem
// for a vm or hardware member, whose container namespace holds the vcan where no
// guest or process can use it.
func TestCANBusReportsVMAndHardwareMembers(t *testing.T) {
	for _, rt := range []schema.Runtime{schema.RuntimeVM, schema.RuntimeHardware} {
		t.Run(string(rt), func(t *testing.T) {
			nodes := []schema.Node{{Name: "hmi", Runtime: schema.RuntimeImage}, {Name: "ecu1", Runtime: rt}}
			got := busMemberProblems(nodes, []schema.Bus{{Name: "canbus-01", Kind: schema.BusKindCAN, Members: []string{"hmi", "ecu1"}}})
			if len(got) != 1 || got[0].Code != CodeBusMemberUnsupported || got[0].Target.Field != "ecu1" {
				t.Fatalf("problems = %+v, want one on ecu1", got)
			}
		})
	}
}

// TestCANBusAcceptsContainerMember checks a CAN bus accepts every runtime
// that runs its own software in its container, network runtimes included.
func TestCANBusAcceptsContainerMember(t *testing.T) {
	accepted := []schema.Runtime{
		schema.RuntimeImage, schema.RuntimePlant, schema.RuntimeController, schema.RuntimeOpenPLC,
		schema.RuntimeNetwork, schema.RuntimeProxy, schema.RuntimeDNS,
	}
	for _, rt := range accepted {
		t.Run(string(rt), func(t *testing.T) {
			nodes := map[string]schema.Node{
				"hmi":  {Name: "hmi", Runtime: schema.RuntimeImage},
				"ecu1": {Name: "ecu1", Runtime: rt},
			}
			if _, err := (rawBus{Name: "canbus-01", Kind: "can", Members: []string{"hmi", "ecu1"}}).validate(nodes); err != nil {
				t.Fatalf("rawBus.validate rejected a %q member on a CAN bus: %v", rt, err)
			}
		})
	}
}
