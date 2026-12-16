package deployment

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// compileToMap compiles a node and unmarshals the spec into a generic map for
// structural assertions.
func compileToMap(t *testing.T, node schema.Node, srcDir string) map[string]any {
	t.Helper()
	data, err := compileSpec(node, nil, srcDir, testManagerConfig())
	if err != nil {
		t.Fatalf("compileSpec: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}
	return m
}

// TestCompileIncludesLoggingBlock checks the logging level, format, and I/O
// snapshot interval passed into compileSpec are carried into the spec's
// logging block, so the runner never hardcodes them.
func TestCompileIncludesLoggingBlock(t *testing.T) {
	node := schema.Node{Name: "hmi", Runtime: schema.RuntimePlant}
	cfg := testManagerConfig()
	cfg.Logging = LoggingConfig{Level: "debug", Format: "json", IOSnapshotIntervalMs: 500}
	data, err := compileSpec(node, nil, "", cfg)
	if err != nil {
		t.Fatalf("compileSpec: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}
	logging, ok := m["logging"].(map[string]any)
	if !ok {
		t.Fatalf("logging block missing: %v", m)
	}
	if logging["level"] != "debug" || logging["format"] != "json" || logging["io_snapshot_interval_ms"] != float64(500) {
		t.Fatalf("logging block wrong: %v", logging)
	}
}

// TestCompileIncludesBusBlock checks the field-bus exchange timeout reaches
// the spec in milliseconds.
func TestCompileIncludesBusBlock(t *testing.T) {
	node := schema.Node{Name: "hmi", Runtime: schema.RuntimePlant}
	cfg := testManagerConfig()
	cfg.BusExchangeTimeout = 1500 * time.Millisecond
	data, err := compileSpec(node, nil, "", cfg)
	if err != nil {
		t.Fatalf("compileSpec: %v", err)
	}
	var spec struct {
		Bus struct {
			ExchangeTimeoutMs int64 `json:"exchange_timeout_ms"`
		} `json:"bus"`
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}
	if spec.Bus.ExchangeTimeoutMs != 1500 {
		t.Fatalf("bus.exchange_timeout_ms = %d, want 1500", spec.Bus.ExchangeTimeoutMs)
	}
}

func TestCompileControllerInlinesScript(t *testing.T) {
	srcDir := t.TempDir()
	const script = "def scan(io, dt):\n    io.data.write('out', 1.0)\n"
	if err := os.WriteFile(filepath.Join(srcDir, "ctrl.py"), []byte(script), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	node := schema.Node{
		Name:    "plc",
		Runtime: schema.RuntimeController,
		Controller: &schema.Controller{
			Script:  "ctrl.py",
			Inputs:  []string{"level"},
			Outputs: []string{"inflow"},
			Step:    50 * time.Millisecond,
		},
		Protocols: []schema.ProtocolBinding{{
			Protocol: "modbus_tcp",
			Role:     "server",
			Config:   map[string]string{"host": "0.0.0.0", "port": "5020"},
			Signals:  map[string]string{"out": "hr:0"},
		}},
	}

	m := compileToMap(t, node, srcDir)
	if m["name"] != "plc" || m["runtime"] != "controller" {
		t.Fatalf("name/runtime wrong: %v", m)
	}
	if _, ok := m["plant"]; ok {
		t.Fatalf("controller spec must not carry a plant block: %v", m)
	}
	controller, ok := m["controller"].(map[string]any)
	if !ok {
		t.Fatalf("controller block missing: %v", m)
	}
	if controller["script"] != script {
		t.Fatalf("script not inlined: %q", controller["script"])
	}
	if controller["step_ms"] != float64(50) {
		t.Fatalf("step_ms wrong: %v", controller["step_ms"])
	}
	if inputs, ok := controller["inputs"].([]any); !ok || len(inputs) != 1 || inputs[0] != "level" {
		t.Fatalf("controller inputs wrong: %v", controller["inputs"])
	}
	if outputs, ok := controller["outputs"].([]any); !ok || len(outputs) != 1 || outputs[0] != "inflow" {
		t.Fatalf("controller outputs wrong: %v", controller["outputs"])
	}
	protocols, ok := m["protocols"].([]any)
	if !ok || len(protocols) != 1 {
		t.Fatalf("protocols wrong: %v", m["protocols"])
	}
	binding := protocols[0].(map[string]any)
	if binding["protocol"] != "modbus_tcp" || binding["role"] != "server" {
		t.Fatalf("binding wrong: %v", binding)
	}
}

func TestCompilePlantScriptInlinedOmitsFMU(t *testing.T) {
	srcDir := t.TempDir()
	const script = "def derivatives(state, inputs):\n    return {'level': inputs['inflow']}\n"
	if err := os.WriteFile(filepath.Join(srcDir, "tank.py"), []byte(script), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	node := schema.Node{
		Name:    "tank",
		Runtime: schema.RuntimePlant,
		Plant: &schema.Plant{
			Script:    "tank.py",
			Sensors:   []string{"level"},
			Actuators: []string{"inflow"},
			Step:      100 * time.Millisecond,
		},
	}

	plant, ok := compileToMap(t, node, srcDir)["plant"].(map[string]any)
	if !ok {
		t.Fatalf("plant block missing")
	}
	if plant["script"] != script {
		t.Fatalf("plant script not inlined: %q", plant["script"])
	}
	if _, ok := plant["fmu"]; ok {
		t.Fatalf("script source must omit fmu: %v", plant)
	}
	if plant["step_ms"] != float64(100) {
		t.Fatalf("step_ms wrong: %v", plant["step_ms"])
	}
}

func TestCompilePlantFMUOmitsScript(t *testing.T) {
	node := schema.Node{
		Name:    "tank",
		Runtime: schema.RuntimePlant,
		Plant: &schema.Plant{
			FMU:     "tank.fmu",
			Sensors: []string{"level"},
			Step:    100 * time.Millisecond,
		},
	}

	plant := compileToMap(t, node, "")["plant"].(map[string]any)
	if plant["fmu"] != fmuMount {
		t.Fatalf("fmu wrong: %v", plant["fmu"])
	}
	if _, ok := plant["script"]; ok {
		t.Fatalf("fmu source must omit script: %v", plant)
	}
}

func TestCompileEmptyProtocolsIsArrayNotNull(t *testing.T) {
	node := schema.Node{Name: "hmi", Runtime: schema.RuntimePlant}
	data, err := compileSpec(node, nil, "", testManagerConfig())
	if err != nil {
		t.Fatalf("compileSpec: %v", err)
	}
	m := compileToMap(t, node, "")
	if _, ok := m["plant"]; ok {
		t.Fatalf("hmi must carry no plant block")
	}
	if _, ok := m["controller"]; ok {
		t.Fatalf("hmi must carry no controller block")
	}
	if protocols, ok := m["protocols"].([]any); !ok || len(protocols) != 0 {
		t.Fatalf("protocols must be an empty array: %s", data)
	}
}

func TestCompileOmitsEmptyBindingMaps(t *testing.T) {
	node := schema.Node{
		Name:      "hmi",
		Runtime:   schema.RuntimePlant,
		Protocols: []schema.ProtocolBinding{{Protocol: "modbus_tcp", Role: "client"}},
	}
	binding := compileToMap(t, node, "")["protocols"].([]any)[0].(map[string]any)
	if _, ok := binding["config"]; ok {
		t.Fatalf("empty config must be omitted: %v", binding)
	}
	if _, ok := binding["signals"]; ok {
		t.Fatalf("empty signals must be omitted: %v", binding)
	}
}

func TestCompileControllerScriptErrors(t *testing.T) {
	srcDir := t.TempDir()
	node := schema.Node{
		Name:       "plc",
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "missing.py", Step: time.Millisecond},
	}
	if _, err := compileSpec(node, nil, srcDir, testManagerConfig()); err == nil {
		t.Fatal("expected an error for a missing script file")
	}

	node.Controller.Script = "../escape.py"
	if _, err := compileSpec(node, nil, srcDir, testManagerConfig()); err == nil {
		t.Fatal("expected an error for a script path escaping the source directory")
	}
}

// TestResolveSrcPathRejectsSymlinkEscape checks a rel path that lexically
// stays under srcDir, but is itself (or sits under) a symlink resolving
// outside it, is rejected rather than silently followed -- a scenario's own
// src/ tree is author-controlled content, the same class of input
// resolveSrcPath's lexical .. check already treats as untrusted.
func TestResolveSrcPathRejectsSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	outside := filepath.Join(dir, "outside")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	target := filepath.Join(outside, "secret.py")
	if err := os.WriteFile(target, []byte("print('x')"), 0o600); err != nil {
		t.Fatalf("write target: %v", err)
	}
	link := filepath.Join(srcDir, "ctrl.py")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not supported in this environment: %v", err)
	}
	if _, err := resolveSrcPath(srcDir, "ctrl.py", "controller script"); err == nil {
		t.Fatal("resolveSrcPath followed a symlink out of the scenario source directory instead of rejecting it")
	}
}

// TestCompileCanopenSlaveResolvesIfaceAndNodeID checks a slave binding's
// authored "bus" resolves into the vcan interface canbus.Manager actually
// creates (vcan0 for the first CAN bus) and "node_id" into the node's
// 1-indexed position among the bus's members. "interval", an unrelated
// config key, must survive untouched.
func TestCompileCanopenSlaveResolvesIfaceAndNodeID(t *testing.T) {
	buses := []schema.Bus{
		{Name: "canbus-01", Kind: schema.BusKindCAN, Members: []string{"plc1", "plc2"}},
	}
	node := schema.Node{
		Name:    "plc2",
		Runtime: schema.RuntimePlant,
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.CanopenProtocol,
			Role:     scenario.CanopenRoleSlave,
			Config:   map[string]string{"bus": "canbus-01", "interval": "2.0"},
			Signals:  map[string]string{"level": "sdo:0x2000"},
		}},
	}
	data, err := compileSpec(node, buses, "", testManagerConfig())
	if err != nil {
		t.Fatalf("compileSpec: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}
	binding := m["protocols"].([]any)[0].(map[string]any)
	cfg := binding["config"].(map[string]any)
	if cfg["iface"] != "vcan0" {
		t.Fatalf("config[iface] = %v, want vcan0", cfg["iface"])
	}
	if cfg["node_id"] != "2" {
		t.Fatalf("config[node_id] = %v, want 2 (plc2's position on the bus)", cfg["node_id"])
	}
	if cfg["interval"] != "2.0" {
		t.Fatalf("config[interval] = %v, want it carried through unchanged", cfg["interval"])
	}
	if _, ok := cfg["bus"]; ok {
		t.Fatalf("config[bus] must not reach the runner: %v", cfg)
	}
}

// TestCompileCanopenMasterResolvesTargetNodeID checks a master binding's
// "node_id" resolves to its authored "target"'s position on the bus, not
// the master's own -- the two roles read the same runner-facing key for
// different things (see canopen_stack.py's own doc comment).
func TestCompileCanopenMasterResolvesTargetNodeID(t *testing.T) {
	buses := []schema.Bus{
		{Name: "canbus-01", Kind: schema.BusKindCAN, Members: []string{"gateway", "plc1", "plc2"}},
	}
	node := schema.Node{
		Name:    "gateway",
		Runtime: schema.RuntimePlant,
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.CanopenProtocol,
			Role:     scenario.CanopenRoleMaster,
			Config:   map[string]string{"bus": "canbus-01", "target": "plc2"},
			Signals:  map[string]string{"level": "sdo:0x2000"},
		}},
	}
	data, err := compileSpec(node, buses, "", testManagerConfig())
	if err != nil {
		t.Fatalf("compileSpec: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}
	cfg := m["protocols"].([]any)[0].(map[string]any)["config"].(map[string]any)
	if cfg["node_id"] != "3" {
		t.Fatalf("config[node_id] = %v, want 3 (plc2's position, not gateway's)", cfg["node_id"])
	}
	if _, ok := cfg["target"]; ok {
		t.Fatalf("config[target] must not reach the runner: %v", cfg)
	}
}

// TestCompileCanopenIndexFollowsBusOrder checks a canopen binding's vcan
// index is its bus's position among the scenario's CAN buses, in authored
// order, the numbering canbus.Manager gives each vcan interface.
func TestCompileCanopenIndexFollowsBusOrder(t *testing.T) {
	buses := []schema.Bus{
		{Name: "canbus-00", Kind: schema.BusKindCAN, Members: []string{"hmi", "plc2"}},
		{Name: "canbus-01", Kind: schema.BusKindCAN, Members: []string{"plc1", "plc2"}},
	}
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimePlant,
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.CanopenProtocol,
			Role:     scenario.CanopenRoleSlave,
			Config:   map[string]string{"bus": "canbus-01"},
			Signals:  map[string]string{"level": "sdo:0x2000"},
		}},
	}
	data, err := compileSpec(node, buses, "", testManagerConfig())
	if err != nil {
		t.Fatalf("compileSpec: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}
	cfg := m["protocols"].([]any)[0].(map[string]any)["config"].(map[string]any)
	if cfg["iface"] != "vcan1" {
		t.Fatalf("config[iface] = %v, want vcan1 (canbus-01 is the second CAN bus)", cfg["iface"])
	}
}

// TestCompileCanopenUnresolvableBusErrors checks compileSpec fails loudly
// rather than silently omitting iface/node_id when buses does not actually
// contain the binding's named bus -- unreachable for a scenario that passed
// validateCanopenBusRefs, so this is the caller-bug defense the function's
// own doc comment describes.
func TestCompileCanopenUnresolvableBusErrors(t *testing.T) {
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimePlant,
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.CanopenProtocol,
			Role:     scenario.CanopenRoleSlave,
			Config:   map[string]string{"bus": "ghost"},
			Signals:  map[string]string{"level": "sdo:0x2000"},
		}},
	}
	if _, err := compileSpec(node, nil, "", testManagerConfig()); err == nil {
		t.Fatal("compileSpec accepted a canopen binding naming a bus not in buses")
	}
}

// TestCompileGooseIcdPublisherRewritesModelConfig checks a goose_icd
// publisher's authored, scenario-relative "model_config" becomes the fixed
// container path stageRunner bind-mounts the actual file at, while every
// other config key carries through unchanged.
func TestCompileGooseIcdPublisherRewritesModelConfig(t *testing.T) {
	node := schema.Node{
		Name:    "ied1",
		Runtime: schema.RuntimeController,
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.GooseIcdProtocol,
			Role:     "publisher",
			Config:   map[string]string{"iface": "eth1", "model_config": "files/model.cfg"},
			Signals:  map[string]string{"trip": "goose_icd:IED1LD0/XCBR1.Pos.stVal"},
		}},
	}
	data, err := compileSpec(node, nil, "", testManagerConfig())
	if err != nil {
		t.Fatalf("compileSpec: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}
	binding := m["protocols"].([]any)[0].(map[string]any)
	cfg := binding["config"].(map[string]any)
	if cfg["model_config"] != gooseIcdModelMount(0) {
		t.Fatalf("config[model_config] = %v, want %v", cfg["model_config"], gooseIcdModelMount(0))
	}
	if cfg["iface"] != "eth1" {
		t.Fatalf("config[iface] = %v, want it carried through unchanged", cfg["iface"])
	}
}

// TestCompileGooseIcdSubscriberLeavesConfigUnchanged checks the rewrite is
// publisher-only: a subscriber has no local model, so its config (host,
// port) must reach the runner exactly as authored.
func TestCompileGooseIcdSubscriberLeavesConfigUnchanged(t *testing.T) {
	node := schema.Node{
		Name:    "scada1",
		Runtime: schema.RuntimeController,
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.GooseIcdProtocol,
			Role:     "subscriber",
			Config:   map[string]string{"host": "10.0.0.1", "port": "102"},
			Signals:  map[string]string{"trip": "goose_icd:IED1LD0/XCBR1.Pos.stVal"},
		}},
	}
	data, err := compileSpec(node, nil, "", testManagerConfig())
	if err != nil {
		t.Fatalf("compileSpec: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}
	binding := m["protocols"].([]any)[0].(map[string]any)
	cfg := binding["config"].(map[string]any)
	if cfg["host"] != "10.0.0.1" || cfg["port"] != "102" {
		t.Fatalf("config = %v, want host/port carried through unchanged", cfg)
	}
}

// TestResolveMqttConfig checks an MQTT client gets the node's name as its
// client id unless the author set one.
func TestResolveMqttConfig(t *testing.T) {
	defaulted := resolveMqttConfig("hmi", schema.ProtocolBinding{Protocol: "mqtt", Role: "client", Config: map[string]string{"host": "broker"}})
	if defaulted["client_id"] != "hmi" || defaulted["host"] != "broker" {
		t.Fatalf("defaulted config = %v", defaulted)
	}
	kept := resolveMqttConfig("hmi", schema.ProtocolBinding{Protocol: "mqtt", Role: "client", Config: map[string]string{"client_id": "scada-1"}})
	if kept["client_id"] != "scada-1" {
		t.Fatalf("authored client id = %q, want scada-1", kept["client_id"])
	}
}

// TestCanopenLookupsMiss checks a bus that is not a CAN bus, and a node that
// is not a bus member, are reported as not found.
func TestCanopenLookupsMiss(t *testing.T) {
	buses := []schema.Bus{{Name: "fieldbus", Kind: schema.BusKind("other")}, {Name: "can0", Kind: schema.BusKindCAN, Members: []string{"a"}}}
	if _, ok := canBusIndex(buses, "fieldbus"); ok {
		t.Error("canBusIndex found a non-CAN bus")
	}
	if i, ok := canBusIndex(buses, "can0"); !ok || i != 0 {
		t.Errorf("canBusIndex(can0) = %d, %v; want 0, true", i, ok)
	}
	if _, ok := canopenNodeID(buses[1], "b"); ok {
		t.Error("canopenNodeID found a non-member")
	}
	b := schema.ProtocolBinding{Protocol: "canopen", Role: "slave", Config: map[string]string{"bus": "fieldbus"}}
	if _, err := resolveCanopenConfig("a", b, buses); err == nil || !strings.Contains(err.Error(), "is not a CAN bus") {
		t.Errorf("resolveCanopenConfig = %v, want the non-CAN bus refused", err)
	}
}
