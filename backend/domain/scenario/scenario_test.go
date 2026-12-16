package scenario

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"heracles/backend/schema"
)

const validYAML = `
id: caldaia-demo
signals:
    - id: temperatura_caldaia
nodes:
    - name: plc1
      image: python:3.12-slim
      cmd: [python, /app/plc.py]
      env: [RATE=10]
      interfaces:
        - name: eth1
          address: 10.0.0.1/24
    - name: hmi
      image: python:3.12-slim
      ui:
        icon: monitor
        label: "Operator HMI"
      interfaces:
        - name: eth1
          address: 10.0.0.2/24
links:
    - endpoints:
        - node: plc1
          iface: eth1
        - node: hmi
          iface: eth1
`

// TestParseMetadata checks the optional display metadata (name, description,
// icon) parses when present and defaults to the zero value when
// omitted.
func TestParseMetadata(t *testing.T) {
	sc, err := Parse(
		[]byte("id: demo\nname: Demo\ndescription: A demo scenario.\nicon: Gauge\n"),
	)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if sc.Name != "Demo" || sc.Description != "A demo scenario." || sc.Icon != "Gauge" {
		t.Fatalf(
			"metadata = %+v, want Name=Demo Description=%q Icon=Gauge",
			sc, "A demo scenario.",
		)
	}

	sc, err = Parse([]byte("id: demo\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if sc.Name != "" || sc.Description != "" || sc.Icon != "" {
		t.Fatalf("metadata = %+v, want all empty when omitted", sc)
	}
}

// TestParseValid checks a well-formed descriptor parses into the expected
// typed values, including the duration.
func TestParseValid(t *testing.T) {
	sc, err := Parse([]byte(validYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if sc.ID != "caldaia-demo" {
		t.Fatalf("ID = %q, want caldaia-demo", sc.ID)
	}
	if len(sc.Signals) != 1 {
		t.Fatalf("got %d signals, want 1", len(sc.Signals))
	}
	s := sc.Signals[0]
	if s.ID != "temperatura_caldaia" {
		t.Fatalf("signal ID = %q", s.ID)
	}

	if len(sc.Nodes) != 2 {
		t.Fatalf("got %d nodes, want 2", len(sc.Nodes))
	}
	n := sc.Nodes[0]
	if n.Name != "plc1" || n.Image == nil || n.Image.Ref != "python:3.12-slim" {
		t.Fatalf("node mapped wrong: %+v", n)
	}
	if len(n.Cmd) != 2 || n.Cmd[0] != "python" || len(n.Env) != 1 || n.Env[0] != "RATE=10" {
		t.Fatalf("node cmd/env mapped wrong: %+v", n)
	}
	if n.UI != nil {
		t.Fatalf("plc1 should have no ui block, got %+v", n.UI)
	}
	hmi := sc.Nodes[1]
	if hmi.UI == nil || hmi.UI.Icon != "monitor" || hmi.UI.Label != "Operator HMI" {
		t.Fatalf("hmi ui block mapped wrong: %+v", hmi.UI)
	}

	if len(sc.Links) != 1 {
		t.Fatalf("got %d links, want 1", len(sc.Links))
	}
	l := sc.Links[0]
	if l.A.Node != "plc1" || l.A.Iface != "eth1" || l.B.Node != "hmi" || l.B.Iface != "eth1" {
		t.Fatalf("link endpoints mapped wrong: %+v", l)
	}
	if a, b := n.Interfaces[0].Address, hmi.Interfaces[0].Address; a != "10.0.0.1/24" || b != "10.0.0.2/24" {
		t.Fatalf("interface addresses mapped wrong: plc1=%q hmi=%q", a, b)
	}
}

// TestParseRuntimes checks the plant (Python script), controller (script with
// field-bus inputs/outputs), and protocol binding blocks parse into the expected
// typed values, and that an omitted runtime defaults to image.
func TestParseRuntimes(t *testing.T) {
	const y = `
id: loop
nodes:
  - name: tank
    runtime: plant
    plant:
      script: programs/tank.py
      sensors: [level]
      actuators: [inflow]
      step: 100ms
  - name: plc
    runtime: controller
    controller:
      script: programs/line_control.py
      inputs: [level]
      outputs: [inflow]
      step: 50ms
    protocols:
      - protocol: modbus_tcp
        role: server
        config: { port: "502" }
        signals: { level: "hr:0", inflow: "hr:2" }
  - name: legacy
    image: python:3.12-slim
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(sc.Nodes) != 3 {
		t.Fatalf("got %d nodes, want 3", len(sc.Nodes))
	}

	tank := sc.Nodes[0]
	if tank.Runtime != schema.RuntimePlant || tank.Image != nil || tank.Plant == nil {
		t.Fatalf("plant node mapped wrong: %+v", tank)
	}
	if tank.Plant.Script != "programs/tank.py" {
		t.Fatalf("plant script mapped wrong: %q", tank.Plant.Script)
	}
	if tank.Plant.Step != 100*time.Millisecond ||
		len(tank.Plant.Sensors) != 1 || tank.Plant.Sensors[0] != "level" ||
		len(tank.Plant.Actuators) != 1 || tank.Plant.Actuators[0] != "inflow" {
		t.Fatalf("plant spec mapped wrong: %+v", tank.Plant)
	}

	plc := sc.Nodes[1]
	if plc.Runtime != schema.RuntimeController || plc.Controller == nil {
		t.Fatalf("controller node mapped wrong: %+v", plc)
	}
	if plc.Controller.Script != "programs/line_control.py" || plc.Controller.Step != 50*time.Millisecond {
		t.Fatalf("controller spec mapped wrong: %+v", plc.Controller)
	}
	if len(plc.Controller.Inputs) != 1 || plc.Controller.Inputs[0] != "level" ||
		len(plc.Controller.Outputs) != 1 || plc.Controller.Outputs[0] != "inflow" {
		t.Fatalf("controller bus I/O mapped wrong: %+v", plc.Controller)
	}
	if len(plc.Protocols) != 1 {
		t.Fatalf("got %d bindings, want 1", len(plc.Protocols))
	}
	b := plc.Protocols[0]
	if b.Protocol != "modbus_tcp" || b.Role != "server" ||
		b.Config["port"] != "502" || b.Signals["level"] != "hr:0" || b.Signals["inflow"] != "hr:2" {
		t.Fatalf("binding mapped wrong: %+v", b)
	}

	legacy := sc.Nodes[2]
	if legacy.Runtime != schema.RuntimeImage || legacy.Image == nil || legacy.Image.Ref != "python:3.12-slim" {
		t.Fatalf("image default mapped wrong: %+v", legacy)
	}
}

// TestParseFMUPlant checks the FMU plant source parses as the alternative to the
// Python script.
func TestParseFMUPlant(t *testing.T) {
	const y = `
id: adv
nodes:
  - name: tank
    runtime: plant
    plant:
      fmu: models/tank.fmu
      sensors: [level]
      step: 10ms
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if sc.Nodes[0].Plant.FMU != "models/tank.fmu" || sc.Nodes[0].Plant.Script != "" {
		t.Fatalf("fmu source mapped wrong: %+v", sc.Nodes[0].Plant)
	}
}

// TestParseDevicePlant checks the hardware-in-the-loop plant source parses: the
// process runs on a real microcontroller named logically, so the scenario stays
// portable and carries no host device path.
func TestParseDevicePlant(t *testing.T) {
	const y = `
id: hil
nodes:
  - name: tank
    runtime: plant
    plant:
      device: mcu-a
      sensors: [level]
      actuators: [pump]
      step: 50ms
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	plant := sc.Nodes[0].Plant
	if plant.Device != "mcu-a" || plant.Script != "" || plant.FMU != "" {
		t.Fatalf("device source mapped wrong: %+v", plant)
	}
}

// TestParsePlantWithNoSignalsYet checks a plant with no sensor or actuator
// parses; only ValidateDeployReady rejects it.
func TestParsePlantWithNoSignalsYet(t *testing.T) {
	const y = `
id: s
nodes:
  - name: tank
    runtime: plant
    plant: {script: x.py, step: 10ms}
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(sc.Nodes[0].Plant.Sensors) != 0 || len(sc.Nodes[0].Plant.Actuators) != 0 {
		t.Fatalf("expected no sensors/actuators, got %+v", sc.Nodes[0].Plant)
	}
}

// TestValidateDeployReady checks the deploy-only constraints on parsed scenarios.
func TestValidateDeployReady(t *testing.T) {
	t.Run("rejects a secret this host does not hold", func(t *testing.T) {
		y := "id: s\nnodes:\n  - {name: n, image: img, env: [\"MODE=x\", \"TOKEN=" + schema.RedactedSecret + "\"]}\n"
		sc, err := Parse([]byte(y))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		err = ValidateDeployReady(sc)
		if err == nil || !strings.Contains(err.Error(), `Node "n": secret Env[TOKEN#0]`) {
			t.Fatalf("ValidateDeployReady = %v, want an unset-secret error naming the node and the env entry", err)
		}
	})

	t.Run("rejects a plant with no sensor and no actuator", func(t *testing.T) {
		const y = `
id: s
nodes:
  - name: tank
    runtime: plant
    plant: {script: x.py, step: 10ms}
`
		sc, err := Parse([]byte(y))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if err := ValidateDeployReady(sc); err == nil {
			t.Fatal("expected an error, got nil")
		}
	})

	t.Run("accepts a plant with at least a sensor", func(t *testing.T) {
		const y = `
id: s
signals: [{id: level}]
nodes:
  - name: tank
    runtime: plant
    plant: {script: x.py, sensors: [level], step: 10ms}
`
		sc, err := Parse([]byte(y))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if err := ValidateDeployReady(sc); err != nil {
			t.Fatalf("ValidateDeployReady: %v", err)
		}
	})

	// The field bus carries only the scenario's declared signals: a runner
	// asking it for any other name fails at its first exchange, so each
	// field-bus list a node names is checked here, before anything starts.
	undeclared := []struct{ name, node string }{
		{"plant sensor", `{name: tank, runtime: plant, plant: {script: x.py, sensors: [level, flow], actuators: [inflow], step: 10ms}}`},
		{"plant actuator", `{name: tank, runtime: plant, plant: {script: x.py, sensors: [level], actuators: [inflow, valve], step: 10ms}}`},
		{"controller input", `{name: plc, runtime: controller, controller: {script: x.py, inputs: [level, flow], outputs: [inflow], step: 10ms}}`},
		{"controller output", `{name: plc, runtime: controller, controller: {script: x.py, inputs: [level], outputs: [inflow, valve], step: 10ms}}`},
		{"openplc input", `{name: plc, runtime: openplc, openplc: {io: {level: "%ID0", flow: "%ID1"}, inputs: [level, flow], step: 10ms}}`},
		{"openplc output", `{name: plc, runtime: openplc, openplc: {io: {inflow: "%QD0", valve: "%QX0.0"}, outputs: [inflow, valve], step: 10ms}}`},
	}
	for _, c := range undeclared {
		t.Run("rejects an undeclared "+c.name, func(t *testing.T) {
			y := "id: s\nsignals: [{id: level}, {id: inflow}]\nnodes:\n  - " + c.node + "\n"
			sc, err := Parse([]byte(y))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			err = ValidateDeployReady(sc)
			if err == nil || !strings.Contains(err.Error(), "not a declared signal") {
				t.Fatalf("ValidateDeployReady = %v, want an undeclared-signal error", err)
			}
		})
	}

	t.Run("accepts field-bus lists that name only declared signals", func(t *testing.T) {
		const y = `
id: s
signals: [{id: level}, {id: inflow}]
nodes:
  - {name: tank, runtime: plant, plant: {script: x.py, sensors: [level], actuators: [inflow], step: 10ms}}
  - {name: plc, runtime: controller, controller: {script: x.py, inputs: [level], outputs: [inflow], step: 10ms}}
`
		sc, err := Parse([]byte(y))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if err := ValidateDeployReady(sc); err != nil {
			t.Fatalf("ValidateDeployReady: %v", err)
		}
	})

	t.Run("rejects a bus with fewer than two members, which Parse accepts", func(t *testing.T) {
		const y = `
id: s
nodes:
  - {name: a, image: img}
buses:
  - {name: canbus-01, kind: can, members: [a]}
`
		sc, err := Parse([]byte(y))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if err := ValidateDeployReady(sc); err == nil {
			t.Fatal("expected an error for a one-member bus, got nil")
		}
	})

	t.Run("accepts a scenario with no plant nodes at all", func(t *testing.T) {
		const y = `
id: s
nodes:
  - name: a
    runtime: controller
    controller: {script: c.py, step: 10ms}
`
		sc, err := Parse([]byte(y))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if err := ValidateDeployReady(sc); err != nil {
			t.Fatalf("ValidateDeployReady: %v", err)
		}
	})
}

// TestParseImageSources checks the image source forms: the bare-string shorthand,
// a build, an agent package variant on a base, and a framework package layer.
func TestParseImageSources(t *testing.T) {
	const y = `
id: img
nodes:
  - name: proxy
    runtime: image
    image:
      build:
        dockerfile: |
          FROM alpine:3.20
          RUN apk add --no-cache socat
  - name: kali
    runtime: image
    image:
      packages:
        base: kalilinux/kali-rolling:latest
        apt: [nmap, tcpdump]
  - name: plc
    runtime: controller
    controller:
      script: logic.py
      step: 100ms
    image:
      packages:
        pip: [numpy]
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	proxy := sc.Nodes[0].Image
	if proxy == nil || proxy.Build == nil ||
		proxy.Build.Dockerfile != "FROM alpine:3.20\nRUN apk add --no-cache socat\n" {
		t.Fatalf("build source mapped wrong: %+v", proxy)
	}
	kali := sc.Nodes[1].Image
	if kali == nil || kali.Packages == nil || kali.Packages.Base != "kalilinux/kali-rolling:latest" ||
		len(kali.Packages.Apt) != 2 {
		t.Fatalf("agent packages mapped wrong: %+v", kali)
	}
	plc := sc.Nodes[2].Image
	if plc == nil || plc.Packages == nil || plc.Packages.Base != "" || len(plc.Packages.Pip) != 1 {
		t.Fatalf("framework packages mapped wrong: %+v", plc)
	}
	if plc.Display() != "packages" || kali.Display() != "packages" {
		t.Fatalf("Display wrong: %q %q", plc.Display(), kali.Display())
	}
}

// TestParseImageMalformedMapping checks a mapping-form image with a
// wrongly-shaped field is rejected.
func TestParseImageMalformedMapping(t *testing.T) {
	const y = `
id: s
nodes:
  - name: n
    runtime: image
    image: {ref: [not, a, scalar]}
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error for a malformed image mapping")
	}
}

// TestParseVM checks a vm node parses into the typed VMSource, that nic defaults
// to e1000 when omitted, and that an omitted ready probe leaves port 0 (the
// DHCP-lease fallback).
func TestParseVM(t *testing.T) {
	const y = `
id: vm
nodes:
  - name: workstation
    runtime: vm
    vm:
      disk: win10.qcow2
      disk_bus: sata
      display: graphical
      cpu: 2
      memory_mib: 4096
      firmware: uefi
      nic: e1000
      ready:
        port: 3389
      usb_image: payload.img
  - name: router
    runtime: vm
    vm:
      disk: vyos.qcow2
      cpu: 1
      memory_mib: 1024
      firmware: bios
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(sc.Nodes) != 2 {
		t.Fatalf("got %d nodes, want 2", len(sc.Nodes))
	}

	ws := sc.Nodes[0]
	if ws.Runtime != schema.RuntimeVM || ws.Image != nil || ws.VM == nil {
		t.Fatalf("vm node mapped wrong: %+v", ws)
	}
	if ws.VM.Disk != "win10.qcow2" || ws.VM.DiskBus != schema.VMDiskBusSATA ||
		ws.VM.Display != schema.VMDisplayGraphical || ws.VM.CPU != 2 ||
		ws.VM.MemoryMiB != 4096 || ws.VM.Firmware != schema.FirmwareUEFI || ws.VM.NIC != "e1000" ||
		ws.VM.Ready.Port != 3389 || ws.VM.USBImage != "payload.img" {
		t.Fatalf("vm spec mapped wrong: %+v", ws.VM)
	}

	router := sc.Nodes[1]
	if router.VM == nil || router.VM.Boot != schema.VMBootDisk || router.VM.DiskBus != schema.VMDiskBusVirtio || router.VM.Firmware != schema.FirmwareBIOS {
		t.Fatalf("appliance vm mapped wrong: %+v", router.VM)
	}
	if router.VM.NIC != "e1000" {
		t.Fatalf("nic default = %q, want e1000", router.VM.NIC)
	}
	if router.VM.Ready.Port != 0 {
		t.Fatalf("ready.port = %d, want 0 (DHCP-lease fallback)", router.VM.Ready.Port)
	}
	if router.VM.USBImage != "" {
		t.Fatalf("usb_image = %q, want empty when the node declares none", router.VM.USBImage)
	}
}

// TestParseVMGatewayAndResolver checks a vm takes a gateway in one linked
// interface's subnet and a resolver naming a dns node, like a container node:
// both reach the guest by DHCP. A resolver naming a node that is not a dns
// node is refused the same way as for a container.
func TestParseVMGatewayAndResolver(t *testing.T) {
	const y = `
id: vm
nodes:
  - name: eng-workstation
    runtime: vm
    gateway: 10.32.0.1
    resolver: site-dns
    interfaces:
      - {name: eth1, address: 10.32.0.30/24}
    vm: {disk: win10.qcow2, disk_bus: sata, display: graphical, cpu: 2, memory_mib: 4096, firmware: uefi}
  - name: eng-fw
    runtime: image
    image: alpine:3.20
    interfaces:
      - {name: eth1, address: 10.32.0.1/24}
  - name: site-dns
    runtime: dns
    image: alpine:3.20
    interfaces:
      - {name: eth1, address: 10.31.0.53/24}
    dns: {records: {broker.dam.lan: 10.31.0.10}}
  - name: site-sw
    runtime: image
    image: alpine:3.20
    interfaces:
      - {name: eth1, address: 10.31.0.1/24}
links:
  - endpoints: [{node: eng-workstation, iface: eth1}, {node: eng-fw, iface: eth1}]
  - endpoints: [{node: site-dns, iface: eth1}, {node: site-sw, iface: eth1}]
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ws := sc.Nodes[0]; ws.Gateway != "10.32.0.1" || ws.Resolver != "site-dns" {
		t.Fatalf("vm gateway/resolver = %q/%q", ws.Gateway, ws.Resolver)
	}
	if _, err := Parse([]byte(strings.Replace(y, "resolver: site-dns", "resolver: eng-fw", 1))); err == nil || !strings.Contains(err.Error(), "not a dns node") {
		t.Fatalf("Parse(resolver naming a router) = %v, want the dns-node refusal", err)
	}
	if _, err := Parse([]byte(strings.Replace(y, "gateway: 10.32.0.1", "gateway: 10.33.0.1", 1))); err == nil || !strings.Contains(err.Error(), "outside the subnet") {
		t.Fatalf("Parse(off-subnet gateway) = %v, want the subnet refusal", err)
	}
}

// TestParseVMUSBImageEscape checks a usb_image path that could escape its
// resolution root is refused at load time, the same way a disk name is.
func TestParseVMUSBImageEscape(t *testing.T) {
	const y = `
id: vm
nodes:
  - name: workstation
    runtime: vm
    vm:
      disk: win10.qcow2
      cpu: 2
      memory_mib: 4096
      firmware: uefi
      usb_image: ../../etc/passwd
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error for a usb_image escaping its resolution root")
	}
}

// TestParseOpenPLC checks a bare openplc-runtime node validates cleanly and
// carries no authored fields: no image (the framework supplies the pinned
// upstream OpenPLC image), no protocols (it is an opaque network node).
func TestParseOpenPLC(t *testing.T) {
	const y = `
id: plc
nodes:
  - name: plc1
    runtime: openplc
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(sc.Nodes) != 1 {
		t.Fatalf("got %d nodes, want 1", len(sc.Nodes))
	}
	plc := sc.Nodes[0]
	if plc.Runtime != schema.RuntimeOpenPLC {
		t.Fatalf("runtime = %q, want openplc", plc.Runtime)
	}
	if plc.Image != nil {
		t.Fatalf("Image = %+v, want nil", plc.Image)
	}
	if len(plc.Protocols) != 0 {
		t.Fatalf("Protocols = %v, want none", plc.Protocols)
	}
	if plc.OpenPLC != nil {
		t.Fatalf("OpenPLC = %+v, want nil (unprogrammed)", plc.OpenPLC)
	}
}

// TestParseOpenPLCProgram checks an openplc node with an authored program
// parses into the typed OpenPLCSource.
func TestParseOpenPLCProgram(t *testing.T) {
	const y = `
id: plc
nodes:
  - name: plc1
    runtime: openplc
    openplc:
      program: files/plc1-program.zip
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	plc := sc.Nodes[0]
	if plc.OpenPLC == nil || plc.OpenPLC.Program != "files/plc1-program.zip" {
		t.Fatalf("OpenPLC = %+v, want the parsed program path", plc.OpenPLC)
	}
}

// TestParseOpenPLCBridge checks an openplc node's io map, field-bus I/O,
// step and protocols parse into the typed OpenPLCSource and bindings.
func TestParseOpenPLCBridge(t *testing.T) {
	const y = `
id: plc
nodes:
  - name: plc1
    runtime: openplc
    openplc:
      program: files/tank.zip
      io: {level: "%ID0", inflow: "%QD0", pump_on: "%QX0.0", setpoint: "%MD0"}
      inputs: [level]
      outputs: [inflow]
      step: 100ms
    protocols:
      - protocol: modbus_tcp
        role: server
        config: {port: "502"}
        signals: {level: "ir:0", setpoint: "hr:0:output", pump_on: "di:0"}
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	o := sc.Nodes[0].OpenPLC
	want := schema.OpenPLCSource{
		Program: "files/tank.zip",
		IO:      map[string]string{"level": "%ID0", "inflow": "%QD0", "pump_on": "%QX0.0", "setpoint": "%MD0"},
		Inputs:  []string{"level"},
		Outputs: []string{"inflow"},
		Step:    100 * time.Millisecond,
	}
	if o == nil || !reflect.DeepEqual(*o, want) {
		t.Fatalf("OpenPLC = %+v, want %+v", o, want)
	}
	if len(sc.Nodes[0].Protocols) != 1 {
		t.Fatalf("protocols = %+v, want the modbus binding", sc.Nodes[0].Protocols)
	}
}

// TestParseRegisterMap checks register_map: accepted on an openplc node's
// Modbus server with no signals of its own, refused anywhere else.
func TestParseRegisterMap(t *testing.T) {
	const node = `
id: plc
nodes:
  - name: plc1
    runtime: %s
    openplc: {io: {speed: "%%QW0"}}
    protocols:
      - protocol: %s
        role: %s
        config: {port: "502", register_map: "%s"}
        signals: %s
`
	cases := []struct {
		name, runtime, protocol, role, value, signals, wantErr string
	}{
		{"openplc server", "openplc", "modbus_tcp", "server", "openplc", "{}", ""},
		{"unknown map", "openplc", "modbus_tcp", "server", "s7", "{}", `register_map "s7" is unknown`},
		{"client role", "openplc", "modbus_tcp", "client", "openplc", "{}", "applies only to a modbus server"},
		{"explicit signals too", "openplc", "modbus_tcp", "server", "openplc", `{speed: "hr:0"}`, "remove the binding's own signals"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(fmt.Sprintf(node, c.runtime, c.protocol, c.role, c.value, c.signals)))
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("Parse error = %v, want it to contain %q", err, c.wantErr)
			}
		})
	}
	const controller = `
id: c
nodes:
  - name: c1
    runtime: controller
    controller: {script: x.py, step: 10ms}
    protocols:
      - protocol: modbus_tcp
        role: server
        config: {port: "502", register_map: openplc}
`
	if _, err := Parse([]byte(controller)); err == nil || !strings.Contains(err.Error(), "needs an openplc node") {
		t.Fatalf("Parse error = %v, want register_map refused on a controller", err)
	}
}

// TestParseModbusIdentity checks two Modbus servers of a node must share
// their identity, while a client's keys do not count.
func TestParseModbusIdentity(t *testing.T) {
	const node = `
id: plc
nodes:
  - name: plc1
    runtime: controller
    controller: {script: x.py, step: 10ms}
    protocols:
      - protocol: modbus_tcp
        role: server
        config: {port: "502", vendor_name: Acme}
      - protocol: modbus_tcp
        role: %s
        config: {port: "503", vendor_name: %s}
`
	cases := []struct {
		name, role, vendor string
		wantErr            bool
	}{
		{"same identity", "server", "Acme", false},
		{"different identity", "server", "Other", true},
		{"client keys ignored", "client", "Other", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(fmt.Sprintf(node, c.role, c.vendor)))
			if !c.wantErr {
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "same identity") {
				t.Fatalf("Parse error = %v, want the identity refused", err)
			}
		})
	}
}

// TestParseOpenPLCGoose checks an openplc node binds goose and goose_icd over
// its io map, with NET_RAW from its own security block.
func TestParseOpenPLCGoose(t *testing.T) {
	const y = `
id: plc
nodes:
  - name: plc1
    runtime: openplc
    security: {cap_add: [NET_RAW]}
    openplc:
      io: {trip: "%QX0.0", level: "%ID0"}
      step: 100ms
    protocols:
      - protocol: goose
        role: publisher
        config: {iface: eth1, dst_mac: "01:0c:cd:01:00:01", appid: "1000", gocbref: "IED/LLN0$GO$gcb", dataset_ref: "IED/LLN0$ds"}
        signals: {trip: "goose:0:bool"}
      - protocol: goose
        role: subscriber
        config: {iface: eth1, dst_mac: "01:0c:cd:01:00:02", appid: "1001", gocbref: "PEER/LLN0$GO$gcb", dataset_ref: "PEER/LLN0$ds"}
        signals: {level: "goose:0:real"}
      - protocol: goose_icd
        role: publisher
        config: {iface: eth1, model_config: files/model.cfg}
        signals: {trip: "goose_icd:simpleIOGenericIO/GGIO1.SPCSO1.stVal"}
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	var protocols []string
	for _, b := range sc.Nodes[0].Protocols {
		protocols = append(protocols, b.Protocol+"/"+b.Role)
	}
	want := []string{"goose/publisher", "goose/subscriber", "goose_icd/publisher"}
	if !reflect.DeepEqual(protocols, want) {
		t.Fatalf("protocols = %v, want %v", protocols, want)
	}
}

// nodeSet builds the byName lookup rawBus.validate expects, one RuntimeImage
// node per name.
func nodeSet(names ...string) map[string]schema.Node {
	m := make(map[string]schema.Node, len(names))
	for _, n := range names {
		m[n] = schema.Node{Name: n, Runtime: schema.RuntimeImage}
	}
	return m
}

// TestParseErrors checks malformed descriptors are rejected with an error.
func TestParseErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"missing scenario id", `
signals: []
`, "scenario id is required"},
		{"missing signal id", `
id: s
signals:
  - {}
`, "id is required"},
		{"removed period field", `
id: s
signals:
  - id: a
    period: 1s
`, "field period not found"},
		{"duplicate signal id", `
id: s
signals:
  - id: a
  - id: a
`, "duplicate signal id \"a\""},
		{"unknown field (typo)", `
id: s
signals:
  - id: a
    perood: 1s
`, "field perood not found"},
		{"node missing name", `
id: s
nodes:
  - image: img
`, "name is required"},
		{"node missing image", `
id: s
nodes:
  - name: plc1
`, "runtime \"image\" requires an image"},
		{"duplicate node name", `
id: s
nodes:
  - name: plc1
    image: img
  - name: plc1
    image: img
`, "duplicate node name \"plc1\""},
		{"link wrong endpoint count", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: a
          iface: eth1
`, "a link needs exactly 2 endpoints, got 1"},
		{"link endpoint missing node", `
id: s
nodes:
    - {name: a, image: img}
    - {name: b, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: ""
          iface: eth1
        - node: b
          iface: eth1
`, "endpoint a: node is required"},
		{"link endpoint unknown node", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: ghost
          iface: eth1
`, "endpoint b: unknown node \"ghost\""},
		{"link endpoint missing iface", `
id: s
nodes:
    - {name: a, image: img}
    - {name: b, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: a
          iface: ""
        - node: b
          iface: eth1
`, "endpoint a: iface is required"},
		{"link joins a node to itself", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1}, {name: eth2}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: a
          iface: eth2
`, "a link must join two different nodes, both are \"a\""},
		{"gateway without an address", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1}], gateway: 10.0.0.1}
    - {name: b, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: b
          iface: eth1
`, "gateway \"10.0.0.1\" is outside the subnet of every interface of node \"a\""},
		{"gateway in cidr form", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1, address: 10.0.0.2/24}], gateway: 10.0.0.1/24}
    - {name: b, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: b
          iface: eth1
`, "invalid gateway \"10.0.0.1/24\": want a bare IP address"},
		{"gateway outside the interface subnet", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1, address: 10.0.0.2/24}], gateway: 192.168.5.1}
    - {name: b, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: b
          iface: eth1
`, "gateway \"192.168.5.1\" is outside the subnet of every interface of node \"a\""},
		{"link address not cidr", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1, address: 10.0.0.1}]}
    - {name: b, image: img, interfaces: [{name: eth1, address: 10.0.0.2/24}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: b
          iface: eth1
`, "interface 0: interface \"eth1\": invalid address \"10.0.0.1\": invalid CIDR address: 10.0.0.1"},
		{"link address on one endpoint only", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}]}
    - {name: b, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: b
          iface: eth1
`, "a link must join two addressed interfaces or two unaddressed ones"},
		{"link endpoints on different subnets", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}]}
    - {name: b, image: img, interfaces: [{name: eth1, address: 10.1.0.2/24}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: b
          iface: eth1
`, "endpoints are on different subnets (10.0.0.1/24 and 10.1.0.2/24); a cable's two ends must"},
		{"link endpoints share one address", `
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}]}
    - {name: b, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: b
          iface: eth1
`, "both endpoints use address 10.0.0.1; a link's two ends need distinct addresses"},
		{"bus unknown kind", `
id: s
nodes:
  - {name: a, image: img}
  - {name: b, image: img}
buses:
  - {name: can0, kind: bogus, members: [a, b]}
`, "unknown bus kind \"bogus\""},
		{"bus member unknown node", `
id: s
nodes:
  - {name: a, image: img}
buses:
  - {name: can0, kind: can, members: [a, ghost]}
`, "bus member \"ghost\" is not a declared node"},
		{"bus duplicate member", `
id: s
nodes:
  - {name: a, image: img}
  - {name: b, image: img}
buses:
  - {name: can0, kind: can, members: [a, b, a]}
`, "duplicate bus member \"a\""},
		{"unknown runtime", `
id: s
nodes:
  - {name: a, runtime: bogus, image: img}
`, "unknown runtime \"bogus\""},
		{"plant runtime without plant block", `
id: s
nodes:
  - {name: a, runtime: plant}
`, "a plant block is required for runtime plant and forbidden otherwise"},
		{"plant block on wrong runtime", `
id: s
nodes:
  - name: a
    image: img
    plant: {script: x.py, sensors: [s], step: 1ms}
`, "a plant block is required for runtime plant and forbidden otherwise"},
		{"controller runtime without controller block", `
id: s
nodes:
  - {name: a, runtime: controller}
`, "a controller block is required for runtime controller and forbidden otherwise"},
		{"controller block on wrong runtime", `
id: s
nodes:
  - name: a
    image: img
    controller: {script: x.py, step: 1ms}
`, "a controller block is required for runtime controller and forbidden otherwise"},
		{"non-image runtime sets image", `
id: s
nodes:
  - name: a
    runtime: plant
    image: img
    plant: {script: x.py, sensors: [s], step: 1ms}
`, "runtime \"plant\" must not set a ref or build image; it runs the framework runner (use"},
		{"unresolved node type", `
id: s
nodes:
  - {name: a, type: kali}
`, "node \"a\" references type \"kali\" but was not resolved"},
		{"image with two sources", `
id: s
nodes:
  - {name: a, image: {ref: r, packages: {apt: [x]}}}
`, "image: set exactly one source: ref, build, or packages"},
		{"image empty mapping", `
id: s
nodes:
  - {name: a, image: {}}
`, "image: set exactly one source: ref, build, or packages"},
		{"build carrying a removed field", `
id: s
nodes:
  - {name: a, runtime: image, image: {build: {dockerfile: "FROM x", base: y}}}
`, "field base not found"},
		{"build with no dockerfile", `
id: s
nodes:
  - {name: a, runtime: image, image: {build: {}}}
`, "image: build: dockerfile is required"},
		{"packages with no apt or pip", `
id: s
nodes:
  - {name: a, runtime: image, image: {packages: {base: b}}}
`, "image: packages: set at least one apt or pip package"},
		{"packages empty apt name", `
id: s
nodes:
  - {name: a, runtime: image, image: {packages: {base: b, apt: ["", curl]}}}
`, "image: packages: a package name must not be empty"},
		{"packages apt name with a newline", "id: s\nnodes:\n  - {name: a, runtime: image, image: {packages: {base: b, apt: [\"curl\\nRUN evil\"]}}}\n", "package name \"curl\\nRUN evil\" must not contain"},
		{"packages base with a newline", "id: s\nnodes:\n  - {name: a, runtime: image, image: {packages: {base: \"debian\\nRUN evil\", apt: [curl]}}}\n", "base must not contain a newline or null byte"},
		{"node name containing a slash", `
id: s
nodes:
  - {name: "../../etc/cron.d/x", image: img}
`, "node name \"../../etc/cron.d/x\" must start with a letter or digit and hold only letters,"},
		{"node name that is exactly ..", `
id: s
nodes:
  - {name: "..", image: img}
`, "node name \"..\" must start with a letter or digit and hold only letters, digits, '_', '.'"},
		{"image carrying an unknown field", `
id: s
nodes:
  - {name: a, runtime: image, image: {build: {dockerfile: "FROM x"}, nonsense: 1}}
`, "field nonsense not found"},
		{"image packages without base", `
id: s
nodes:
  - {name: a, runtime: image, image: {packages: {apt: [curl]}}}
`, "runtime \"image\" packages need a base image"},
		{"framework packages with base", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: p.py, sensors: [s], actuators: [a], step: 10ms}
    image: {packages: {base: b, apt: [curl]}}
`, "runtime \"plant\" packages must not set a base; they layer on the runner image"},
		{"bus as a node runtime", `
id: s
nodes:
  - name: a
    runtime: bus
`, "runtime \"bus\" is a shared medium, not a node; declare it under the scenario's `buses:`"},
		{"framework runtime sets build", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: p.py, sensors: [s], actuators: [a], step: 10ms}
    image: {build: {dockerfile: "FROM x"}}
`, "runtime \"plant\" must not set a ref or build image; it runs the framework runner (use"},
		{"plant with no source", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {sensors: [s], step: 1ms}
`, "plant: set exactly one source: script, fmu or device"},
		{"plant with both sources", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: x.py, fmu: m.fmu, sensors: [s], step: 1ms}
`, "plant: set exactly one source: script, fmu or device"},
		{"plant with a script and a device", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: x.py, device: mcu-a, sensors: [s], step: 1ms}
`, "plant: set exactly one source: script, fmu or device"},
		{"plant device written as a host path", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {device: /dev/ttyACM0, sensors: [s], step: 1ms}
`, "plant: device \"/dev/ttyACM0\" is a host path; name a logical device from the host's"},
		{"controller duplicate input", `
id: s
nodes:
  - name: a
    runtime: controller
    controller: {script: c.py, inputs: [x, x], step: 1ms}
`, "controller: duplicate input \"x\""},
		{"node negative resources cpu", `
id: s
nodes:
  - {name: a, image: img, resources: {cpu: -1}}
`, "resources: resources cpu must be non-negative, got -1"},
		{"controller duplicate output", `
id: s
nodes:
  - name: a
    runtime: controller
    controller: {script: c.py, outputs: [y, y], step: 1ms}
`, "controller: duplicate output \"y\""},
		{"plant duplicate actuator", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: x.py, actuators: [v, v], step: 1ms}
`, "plant: duplicate actuator \"v\""},
		{"plant duplicate sensor", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: x.py, sensors: [s, s], step: 1ms}
`, "plant: duplicate sensor \"s\""},
		{"plant empty sensor name", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: x.py, sensors: ["", s], step: 1ms}
`, "plant: sensor name must not be empty"},
		{"plant malformed step", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: x.py, sensors: [s], step: nonsense}
`, "plant: invalid step \"nonsense\": time: invalid duration \"nonsense\""},
		{"plant non-positive step", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: x.py, sensors: [s], step: 0s}
`, "plant: step must be positive, got 0s"},
		{"plant sub-millisecond step", `
id: s
nodes:
  - name: a
    runtime: plant
    plant: {script: x.py, sensors: [s], step: 500us}
`, "plant: step must be at least 1ms, got 500µs"},
		{"controller missing script", `
id: s
nodes:
  - name: a
    runtime: controller
    controller: {step: 1ms}
`, "controller: controller script is required"},
		{"controller non-positive step", `
id: s
nodes:
  - name: a
    runtime: controller
    controller: {script: c.py, step: 0s}
`, "controller: step must be positive, got 0s"},
		{"binding unknown protocol", `
id: s
nodes:
  - name: a
    image: img
    protocols:
      - {protocol: carrier_pigeon, role: server}
`, "protocol binding 0: unknown protocol \"carrier_pigeon\""},
		{"binding unknown role", `
id: s
nodes:
  - name: a
    image: img
    protocols:
      - {protocol: modbus_tcp, role: overlord}
`, "protocol binding 0: protocol \"modbus_tcp\" has no role \"overlord\""},
		{"binding bad modbus address", `
id: s
nodes:
  - name: a
    image: img
    protocols:
      - {protocol: modbus_tcp, role: server, signals: {level: "xx:0"}}
`, "protocol binding 0: signal \"level\": unknown modbus space \"xx\" (want hr, ir, coil, di)"},
		{"binding empty tag address", `
id: s
nodes:
  - name: a
    image: img
    protocols:
      - {protocol: ethernet_ip, role: client, signals: {level: "  "}}
`, "has an invalid tag name \"  \""},
		{"binding bad canopen address", `
id: s
nodes:
  - name: a
    image: img
    protocols:
      - {protocol: canopen, role: slave, signals: {level: "pdo:0x2000"}}
`, "protocol binding 0: signal \"level\": canopen address \"pdo:0x2000\" must be"},
		{"binding canopen index out of range", `
id: s
nodes:
  - name: a
    image: img
    protocols:
      - {protocol: canopen, role: slave, signals: {level: "sdo:0x10000"}}
`, "protocol binding 0: signal \"level\": canopen address \"sdo:0x10000\" has an invalid index:"},
		{"vm runtime without vm block", `
id: s
nodes:
  - {name: a, runtime: vm}
`, "a vm block is required for runtime vm and forbidden otherwise"},
		{"vm block on wrong runtime", `
id: s
nodes:
  - name: a
    image: img
    vm: {disk: d.qcow2, cpu: 1, memory_mib: 512, firmware: bios}
`, "a vm block is required for runtime vm and forbidden otherwise"},
		{"vm sets an image", `
id: s
nodes:
  - name: a
    runtime: vm
    image: img
    vm: {disk: d.qcow2, cpu: 1, memory_mib: 512, firmware: bios}
`, "runtime \"vm\" must not set an image; the framework supplies the qemu-runner"},
		{"vm sets protocols", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {disk: d.qcow2, cpu: 1, memory_mib: 512, firmware: bios}
    protocols:
      - {protocol: modbus_tcp, role: server}
`, "runtime \"vm\" must not set protocols"},
		{"vm sets radios", `
id: s
nodes:
    - name: a
      runtime: vm
      vm: {disk: d.qcow2, cpu: 1, memory_mib: 512, firmware: bios}
      interfaces:
        - name: wlan0
          mac: 52:54:00:72:dc:9a
          radio: {role: ap, ssid: plant-wifi, frequency_mhz: 2412}
`, "interface 0: interface \"wlan0\": a vm guest cannot reach the simulated wifi medium, so it"},
		{"network missing image", `
id: s
nodes:
  - {name: a, runtime: network}
`, "runtime \"network\" requires an image"},
		{"network sets protocols", `
id: s
nodes:
  - name: a
    runtime: network
    image: {ref: bridge-img}
    protocols:
      - {protocol: modbus_tcp, role: server}
`, "runtime \"network\" must not set protocols"},
		{"vm missing disk", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {cpu: 1, memory_mib: 512, firmware: bios}
`, "vm: disk is required"},
		{"vm disk with parent traversal", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {disk: ../../etc/shadow, cpu: 1, memory_mib: 512, firmware: bios}
`, "vm: disk \"../../etc/shadow\" must not contain \"..\""},
		{"vm disk absolute path", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {disk: /etc/shadow, cpu: 1, memory_mib: 512, firmware: bios}
`, "vm: disk \"/etc/shadow\" must be a relative path"},
		{"vm unknown kind", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {disk: d.qcow2, kind: bogus, cpu: 1, memory_mib: 512, firmware: bios}
`, "vm: unknown kind \"bogus\""},
		{"vm non-positive cpu", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {disk: d.qcow2, cpu: 0, memory_mib: 512, firmware: bios}
`, "vm: cpu must be positive, got 0"},
		{"vm non-positive memory", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {disk: d.qcow2, cpu: 1, memory_mib: 0, firmware: bios}
`, "vm: memory_mib must be positive, got 0"},
		{"vm unknown firmware", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {disk: d.qcow2, cpu: 1, memory_mib: 512, firmware: coreboot}
`, "vm: unknown firmware \"coreboot\", want uefi or bios"},
		{"vm unknown nic", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {disk: d.qcow2, cpu: 1, memory_mib: 512, firmware: bios, nic: rtl8139}
`, "vm: unknown nic \"rtl8139\", want e1000 or virtio"},
		{"vm ready port out of range", `
id: s
nodes:
  - name: a
    runtime: vm
    vm: {disk: d.qcow2, cpu: 1, memory_mib: 512, firmware: bios, ready: {port: 70000}}
`, "vm: ready.port must be in [0, 65535], got 70000"},
		{"vm sets cmd", `
id: s
nodes:
  - name: a
    runtime: vm
    cmd: [boot]
    vm: {disk: d.qcow2, cpu: 1, memory_mib: 512, firmware: bios}
`, "runtime \"vm\" must not set cmd"},
		{"radio non-positive frequency", `
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: net, frequency_mhz: 0}
`, "interface 0: interface \"wlan0\" radio: frequency_mhz: frequency 0 MHz is not a 2.4 GHz"},
		{"radio missing ssid", `
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, frequency_mhz: 2412}
`, "interface 0: interface \"wlan0\" radio: ssid is required"},
		{"radio unknown role", `
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: repeater, ssid: net, frequency_mhz: 2412}
`, "interface 0: interface \"wlan0\" radio: unknown role \"repeater\"; want ap, station, monitor,"},
		{"radio bridge on a station", `
id: s
nodes:
    - name: sta
      image: img
      interfaces:
        - name: wlan0
          radio: {role: station, ssid: net, frequency_mhz: 2412, bridge: br0}
`, "interface 0: interface \"wlan0\" radio: bridge is only valid for role ap, got role \"station\""},
		{"radio monitor with ssid", `
id: s
nodes:
    - name: sniffer
      image: img
      interfaces:
        - name: wlan0
          radio: {role: monitor, ssid: net, frequency_mhz: 2412}
`, "interface 0: interface \"wlan0\" radio: ssid is not valid for role monitor, got \"net\""},
		{"radio monitor with security", `
id: s
nodes:
    - name: sniffer
      image: img
      interfaces:
        - name: wlan0
          radio: {role: monitor, frequency_mhz: 2412, security: {mode: wpa2-psk, passphrase: labpass1}}
`, "interface 0: interface \"wlan0\" radio: security is not valid for role monitor"},
		{"radio monitor with bridge", `
id: s
nodes:
    - name: sniffer
      image: img
      interfaces:
        - name: wlan0
          radio: {role: monitor, frequency_mhz: 2412, bridge: br0}
`, "interface 0: interface \"wlan0\" radio: bridge is only valid for role ap, got role \"monitor\""},
		{"endpoint names a monitor radio", `
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: net, frequency_mhz: 2412}
    - name: sniffer
      image: img
      interfaces:
        - name: wlan0
          radio: {role: monitor, frequency_mhz: 2412}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sniffer
          iface: wlan0
`, "endpoint b: node \"sniffer\" radio \"wlan0\" has role monitor and cannot terminate a link"},
		{"radio mesh with bridge", `
id: s
nodes:
    - name: mp1
      image: img
      interfaces:
        - name: wlan0
          radio: {role: mesh, ssid: backhaul, frequency_mhz: 2412, bridge: br0}
`, "interface 0: interface \"wlan0\" radio: bridge is only valid for role ap, got role \"mesh\""},
		{"radio mesh with wep", `
id: s
nodes:
    - name: mp1
      image: img
      interfaces:
        - name: wlan0
          radio: {role: mesh, ssid: backhaul, frequency_mhz: 2412, security: {mode: wep, passphrase: abcde}}
`, "interface 0: interface \"wlan0\" radio: wep is not valid for role mesh"},
		{"radio mesh with no ssid", `
id: s
nodes:
    - name: mp1
      image: img
      interfaces:
        - name: wlan0
          radio: {role: mesh, frequency_mhz: 2412}
`, "interface 0: interface \"wlan0\" radio: ssid is required"},
		{"mesh radio linked to an ap radio", `
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: net, frequency_mhz: 2412}
    - name: mp1
      image: img
      interfaces:
        - name: wlan0
          radio: {role: mesh, ssid: net, frequency_mhz: 2412}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: mp1
          iface: wlan0
`, "a mesh radio may only link to another mesh radio, got \"ap\" and \"mesh\""},
		{"duplicate interface name on a node", `
id: s
nodes:
    - name: repeater
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: downstream, frequency_mhz: 5180}
        - name: wlan0
          radio: {role: station, ssid: upstream, frequency_mhz: 2412}
`, "interface 1: duplicate interface name \"wlan0\" on node \"repeater\""},
		{"wireless link with no ap endpoint", `
id: s
nodes:
    - name: a
      image: img
      interfaces:
        - name: wlan0
          radio: {role: station, ssid: net, frequency_mhz: 2412}
    - name: b
      image: img
      interfaces:
        - name: wlan0
          radio: {role: station, ssid: net, frequency_mhz: 2412}
links:
    - endpoints:
        - node: a
          iface: wlan0
        - node: b
          iface: wlan0
`, "a wireless link must join exactly one ap radio and one station radio, both are \"station\""},
		{"wireless link with both endpoints as ap", `
id: s
nodes:
    - name: a
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: net, frequency_mhz: 2412}
    - name: b
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: net, frequency_mhz: 2412}
links:
    - endpoints:
        - node: a
          iface: wlan0
        - node: b
          iface: wlan0
`, "a wireless link must join exactly one ap radio and one station radio, both are \"ap\""},
		{"wireless link endpoints disagree on ssid", `
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: net-a, frequency_mhz: 2412}
    - name: sta
      image: img
      interfaces:
        - name: wlan0
          radio: {role: station, ssid: net-b, frequency_mhz: 2412}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sta
          iface: wlan0
`, "wireless link endpoints disagree on ssid: \"net-a\" vs \"net-b\""},
		{"link between a wired interface and a radio", `
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: net, frequency_mhz: 2412}
    - {name: sta, image: img, interfaces: [{name: eth0}]}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sta
          iface: eth0
`, "a link's two endpoints must both be wired or both be radios"},
		{"endpoint sets neither iface nor radio", `
id: s
nodes:
    - {name: a, image: img}
    - {name: b, image: img, interfaces: [{name: eth0}]}
links:
    - endpoints:
        - node: a
          iface: ""
        - node: b
          iface: eth0
`, "endpoint a: iface is required"},
		{"endpoint names a wired interface opposite a radio", `
id: s
nodes:
    - {name: ap, image: img, interfaces: [{name: wlan0, radio: {role: ap, ssid: net, frequency_mhz: 2412}}, {name: wlan1}]}
    - {name: sta, image: img, interfaces: [{name: wlan0, radio: {role: station, ssid: net, frequency_mhz: 2412}}]}
links:
    - endpoints:
        - node: ap
          iface: wlan1
        - node: sta
          iface: wlan0
`, "a link's two endpoints must both be wired or both be radios"},
		{"bind relative container path", `
id: s
nodes:
  - {name: a, image: img, binds: ["/opt/plugin:opt/plugin"]}
`, "bind \"/opt/plugin:opt/plugin\": container path must be absolute"},
		{"bind bad ro suffix", `
id: s
nodes:
  - {name: a, image: img, binds: ["/opt/plugin:/opt/plugin:rw"]}
`, "bind \"/opt/plugin:/opt/plugin:rw\": third segment must be \"ro\""},
		{"bind wrong shape", `
id: s
nodes:
  - {name: a, image: img, binds: ["/opt/plugin"]}
`, "bind \"/opt/plugin\" must be \"hostPath:containerPath[:ro]\""},
		{"published port bad shape", `
id: s
nodes:
  - {name: a, image: img, published_ports: ["8080"]}
`, "published port \"8080\" must be \"hostPort:containerPort[/proto]\""},
		{"published port out of range", `
id: s
nodes:
  - {name: a, image: img, published_ports: ["8080:70000"]}
`, "published port \"8080:70000\": port \"70000\" must be between 1 and 65535"},
		{"published port host out of range", `
id: s
nodes:
  - {name: a, image: img, published_ports: ["70000:8080"]}
`, "published port \"70000:8080\": port \"70000\" must be between 1 and 65535"},
		{"published port bad proto", `
id: s
nodes:
  - {name: a, image: img, published_ports: ["8080:80/quic"]}
`, "published port \"8080:80/quic\": proto must be \"tcp\" or \"udp\""},
		{"malformed yaml", `id: : :`, "mapping values are not allowed"},
		{"openplc with image", `
id: s
nodes:
  - name: plc1
    runtime: openplc
    image: {ref: alpine:3.20}
`, "runtime \"openplc\" must not set an image; the framework supplies the pinned OpenPLC image"},
		{"openplc binding a signal outside its io map", `
id: s
nodes:
  - name: plc1
    runtime: openplc
    openplc: {io: {level: "%ID0"}, step: 100ms}
    protocols:
      - protocol: modbus_tcp
        role: server
        config: {port: "502"}
        signals: {flow: "ir:0"}
`, "protocol binding 0: signal \"flow\" is not a PLC variable: add it to the openplc io map"},
		{"openplc goose binding a signal outside its io map", `
id: s
nodes:
  - name: plc1
    runtime: openplc
    openplc: {io: {trip: "%QX0.0"}, step: 100ms}
    protocols:
      - protocol: goose
        role: publisher
        config: {iface: eth1, dst_mac: "01:0c:cd:01:00:01", appid: "1000", gocbref: "IED/LLN0$GO$gcb", dataset_ref: "IED/LLN0$ds"}
        signals: {breaker: "goose:0:bool"}
`, "protocol binding 0: signal \"breaker\" is not a PLC variable: add it to the openplc io map"},
		{"openplc io with a bad address", `
id: s
nodes:
  - name: plc1
    runtime: openplc
    openplc: {io: {level: "%IX0"}, step: 100ms}
`, "openplc: io \"level\": \"%IX0\" needs a bit from 0 to 7 (%IX<byte>.<bit>)"},
		{"openplc input on an output variable", `
id: s
nodes:
  - name: plc1
    runtime: openplc
    openplc: {io: {level: "%QD0"}, inputs: [level], step: 100ms}
`, "openplc: input \"level\" is mapped to output %QD0: the program overwrites it every scan;"},
		{"openplc field-bus signal without an io entry", `
id: s
nodes:
  - name: plc1
    runtime: openplc
    openplc: {io: {level: "%ID0"}, outputs: [inflow], step: 100ms}
`, "openplc: field-bus signal \"inflow\" has no io entry"},
		{"openplc with cmd", `
id: s
nodes:
  - name: plc1
    runtime: openplc
    cmd: ["/bin/sh"]
`, "runtime \"openplc\" must not set cmd"},
		{"openplc with script", `
id: s
nodes:
  - name: plc1
    runtime: openplc
    script: files/plc1.sh
`, "runtime \"openplc\" must not set script"},
		{"openplc block on wrong runtime", `
id: s
nodes:
  - name: a
    image: img
    openplc:
      program: files/a-program.zip
`, "an openplc block is forbidden outside runtime openplc"},
		{"annotation unknown kind", `
id: s
annotations:
  - id: note-1
    kind: sticky
    text: hello
`, "unknown kind \"sticky\"; want arrow, boundary, zone, subnetLabel, text, image, or shape"},
		{"shape annotation unknown geometry", `
id: s
annotations:
  - id: shape-1
    kind: shape
    geometry: hexagon
`, "unknown shape geometry \"hexagon\"; want rectangle, ellipse, or triangle"},
		{"shape annotation without geometry", `
id: s
annotations:
  - id: shape-1
    kind: shape
`, "unknown shape geometry \"\"; want rectangle, ellipse, or triangle"},
		{"arrow anchored to an unknown node", `
id: s
annotations:
  - {id: a1, kind: arrow, start_anchor: {node: ghost, side: top}}
`, "annotation 0: start_anchor: unknown node \"ghost\""},
		{"arrow anchor without a node", `
id: s
annotations:
  - {id: a1, kind: arrow, end_anchor: {side: top}}
`, "annotation 0: end_anchor: unknown node \"\""},
		{"arrow anchored to an unknown side", `
id: s
nodes:
  - {name: a, image: img}
annotations:
  - {id: a1, kind: arrow, end_anchor: {node: a, side: middle}}
`, "annotation 0: end_anchor: unknown side \"middle\"; want top, right, bottom, or left"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}
