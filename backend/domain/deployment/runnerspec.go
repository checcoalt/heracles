package deployment

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// runnerSpec is the JSON spec the node runner reads (runners/node-runner's
// spec.py): what a node runs, durations in milliseconds. It carries exactly one
// of the plant, controller and openplc blocks, which tells the node's kind.
type runnerSpec struct {
	Name       string            `json:"name"`
	Plant      *runnerPlant      `json:"plant,omitempty"`
	Controller *runnerController `json:"controller,omitempty"`
	OpenPLC    *runnerOpenPLC    `json:"openplc,omitempty"`
	Protocols  []runnerBinding   `json:"protocols"`
	Logging    runnerLogging     `json:"logging"`
	Bus        runnerBus         `json:"bus"`
}

// runnerBus is the field-bus block: the bound of one exchange with the bus.
type runnerBus struct {
	ExchangeTimeoutMs int64 `json:"exchange_timeout_ms"`
}

// runnerLogging is the logging block: level, format and I/O snapshot cadence.
type runnerLogging struct {
	Level                string `json:"level"`
	Format               string `json:"format"`
	IOSnapshotIntervalMs int64  `json:"io_snapshot_interval_ms"`
}

// runnerPlant is the plant block: one source (the inlined script, the FMU's
// mount path, or the logical name of a real device, opened at
// hilDeviceMount), the process I/O and the step.
type runnerPlant struct {
	Script             string   `json:"script,omitempty"`
	FMU                string   `json:"fmu,omitempty"`
	Device             string   `json:"device,omitempty"`
	HandshakeTimeoutMs int64    `json:"handshake_timeout_ms,omitempty"`
	Sensors            []string `json:"sensors,omitempty"`
	Actuators          []string `json:"actuators,omitempty"`
	StepMs             int64    `json:"step_ms"`
}

// runnerController is the controller block: the inlined script, the signals
// it reads and writes, and the scan step.
type runnerController struct {
	Script  string   `json:"script"`
	Inputs  []string `json:"inputs,omitempty"`
	Outputs []string `json:"outputs,omitempty"`
	StepMs  int64    `json:"step_ms"`
}

// runnerOpenPLC is the openplc block, read by the bridge plugin: signal names
// to located variables, the signals it pulls and pushes, and its sync step.
type runnerOpenPLC struct {
	IO      map[string]string `json:"io"`
	Inputs  []string          `json:"inputs,omitempty"`
	Outputs []string          `json:"outputs,omitempty"`
	StepMs  int64             `json:"step_ms"`
}

// runnerBinding is one protocol binding; empty maps are omitted.
type runnerBinding struct {
	Protocol string            `json:"protocol"`
	Role     string            `json:"role"`
	Config   map[string]string `json:"config,omitempty"`
	Signals  map[string]string `json:"signals,omitempty"`
}

// compileSpec compiles a validated node into the runner's JSON spec, with
// its scripts read from srcDir and inlined, its bindings resolved against
// buses, and the logging, handshake and bus settings of cfg.
func compileSpec(node schema.Node, buses []schema.Bus, srcDir string, cfg ManagerConfig) ([]byte, error) {
	protocols, err := compileBindings(node.Name, node.Protocols, buses)
	if err != nil {
		return nil, err
	}
	spec := runnerSpec{
		Name:      node.Name,
		Protocols: protocols,
		Logging: runnerLogging{
			Level:                cfg.Logging.Level,
			Format:               cfg.Logging.Format,
			IOSnapshotIntervalMs: cfg.Logging.IOSnapshotIntervalMs,
		},
		Bus: runnerBus{ExchangeTimeoutMs: millis(cfg.BusExchangeTimeout)},
	}
	if node.Plant != nil {
		plant := &runnerPlant{
			Device:    node.Plant.Device,
			Sensors:   node.Plant.Sensors,
			Actuators: node.Plant.Actuators,
			StepMs:    millis(node.Plant.Step),
		}
		if node.Plant.Device != "" {
			plant.HandshakeTimeoutMs = cfg.Hardware.HandshakeMs
		}
		if node.Plant.Script != "" {
			script, err := readScript(srcDir, node.Plant.Script, "plant")
			if err != nil {
				return nil, err
			}
			plant.Script = script
		}
		if node.Plant.FMU != "" {
			plant.FMU = fmuMount
		}
		spec.Plant = plant
	}
	if node.Controller != nil {
		script, err := readScript(srcDir, node.Controller.Script, "controller")
		if err != nil {
			return nil, err
		}
		spec.Controller = &runnerController{
			Script:  script,
			Inputs:  node.Controller.Inputs,
			Outputs: node.Controller.Outputs,
			StepMs:  millis(node.Controller.Step),
		}
	}
	if node.OpenPLC != nil {
		spec.OpenPLC = &runnerOpenPLC{
			IO:      node.OpenPLC.IO,
			Inputs:  node.OpenPLC.Inputs,
			Outputs: node.OpenPLC.Outputs,
			StepMs:  millis(node.OpenPLC.Step),
		}
	}
	return json.Marshal(spec)
}

// compileBindings maps a node's bindings to the spec, never nil. canopen,
// goose_icd, OPC UA and MQTT client configs are resolved for the runner;
// any other passes through.
func compileBindings(nodeName string, bindings []schema.ProtocolBinding, buses []schema.Bus) ([]runnerBinding, error) {
	out := make([]runnerBinding, 0, len(bindings))
	for i, b := range bindings {
		cfg := b.Config
		switch {
		case b.Protocol == scenario.CanopenProtocol:
			resolved, err := resolveCanopenConfig(nodeName, b, buses)
			if err != nil {
				return nil, err
			}
			cfg = resolved
		case b.Protocol == scenario.GooseIcdProtocol:
			cfg = resolveGooseIcdConfig(b, i)
		case b.Protocol == scenario.OpcuaProtocol:
			cfg = resolveOpcuaConfig(nodeName, b)
		case b.Protocol == scenario.MqttProtocol && b.Role == scenario.MqttRoleClient:
			cfg = resolveMqttConfig(nodeName, b)
		}
		out = append(out, runnerBinding{
			Protocol: b.Protocol,
			Role:     b.Role,
			Config:   cfg,
			Signals:  b.Signals,
		})
	}
	return out, nil
}

// resolveGooseIcdConfig points a goose_icd binding's model config at its
// mount (gooseIcdModelMount).
func resolveGooseIcdConfig(b schema.ProtocolBinding, index int) map[string]string {
	cfg := maps.Clone(b.Config)
	if _, ok := cfg[scenario.GooseIcdConfigModel]; ok {
		cfg[scenario.GooseIcdConfigModel] = gooseIcdModelMount(index)
	}
	return cfg
}

// resolveMqttConfig gives an MQTT client binding the node's name as its
// client id when the author set none, since a broker needs one per session.
func resolveMqttConfig(nodeName string, b schema.ProtocolBinding) map[string]string {
	cfg := make(map[string]string, len(b.Config)+1)
	for k, v := range b.Config {
		cfg[k] = v
	}
	if cfg[scenario.MqttConfigClientID] == "" {
		cfg[scenario.MqttConfigClientID] = nodeName
	}
	return cfg
}

// resolveCanopenConfig replaces a canopen binding's "bus" with "iface", the
// interface nodeName has on it. On a validated scenario the lookup cannot fail.
func resolveCanopenConfig(nodeName string, b schema.ProtocolBinding, buses []schema.Bus) (map[string]string, error) {
	name := b.Config[scenario.CanopenConfigBus]
	for _, bus := range buses {
		if member, on := bus.Member(nodeName); on && bus.Name == name {
			cfg := maps.Clone(b.Config)
			delete(cfg, scenario.CanopenConfigBus)
			cfg["iface"] = member.Iface
			return cfg, nil
		}
	}
	return nil, fmt.Errorf("node %q is on no CAN bus %q", nodeName, name)
}

// millis converts d to whole milliseconds.
func millis(d time.Duration) int64 {
	return int64(d / time.Millisecond)
}

// resolveSrcPath resolves rel under srcDir, rejecting a path that escapes
// it lexically or through a symlink. desc names the field in errors.
func resolveSrcPath(srcDir, rel, desc string) (string, error) {
	base := filepath.Clean(srcDir)
	path := filepath.Clean(filepath.Join(base, rel))
	if path != base && !strings.HasPrefix(path, base+string(os.PathSeparator)) {
		return "", fmt.Errorf("%s %q escapes the scenario source directory", desc, rel)
	}
	if err := requireContainedAfterSymlinks(base, path, desc+" "+rel); err != nil {
		return "", err
	}
	return path, nil
}

// srcFile returns the path and state of the regular file rel names under srcDir,
// confined to it as resolveSrcPath does. desc names the field in errors.
func srcFile(srcDir, rel, desc string) (string, os.FileInfo, error) {
	path, err := resolveSrcPath(srcDir, rel, desc)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		// Without the host's path, which means nothing to the scenario's author
		return "", nil, fmt.Errorf("%s %q: %w", desc, rel, errors.Unwrap(err))
	}
	if info.IsDir() {
		return "", nil, fmt.Errorf("%s %q is a folder: name one of its files", desc, rel)
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s %q is not a regular file", desc, rel)
	}
	return path, info, nil
}

// requireContainedAfterSymlinks rejects path when it exists and resolves
// outside base through a symlink.
func requireContainedAfterSymlinks(base, path, desc string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil
	}
	resolvedBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		resolvedBase = base
	}
	if resolved != resolvedBase && !strings.HasPrefix(resolved, resolvedBase+string(os.PathSeparator)) {
		return fmt.Errorf("%s resolves outside its allowed root via a symlink", desc)
	}
	return nil
}

// readScript reads the authored file rel under srcDir; kind names the
// field in errors.
func readScript(srcDir, rel, kind string) (string, error) {
	path, err := resolveSrcPath(srcDir, rel, kind+" script")
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path) // #nosec G304 -- resolveSrcPath confined path to srcDir.
	if err != nil {
		return "", fmt.Errorf("read %s script %q: %w", kind, rel, err)
	}
	return string(data), nil
}
