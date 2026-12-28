package scenario

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// problemKey is what a rule decides about a problem; texts are checked
// apart, for not being empty and for naming the target.
type problemKey struct {
	Code    string
	Target  ProblemTarget
	Section string
}

// keysOf returns the decided part of each problem, in order.
func keysOf(problems []Problem) []problemKey {
	out := make([]problemKey, len(problems))
	for i, p := range problems {
		out[i] = problemKey{p.Code, p.Target, p.Section}
	}
	return out
}

// refusal joins problems into the error a deploy is refused with, nil for none.
func refusal(problems []Problem) error {
	errs := make([]error, len(problems))
	for i, p := range problems {
		errs[i] = p
	}
	return errors.Join(errs...)
}

// parseScenario parses y or fails the test.
func parseScenario(t *testing.T, y string) *schema.Scenario {
	t.Helper()
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return sc
}

// withSignals gives sc's plants and controllers the signals their code would
// declare, as domain/nodesignals does before a deploy is checked: each use is
// "<node> reads|writes <signal>...".
func withSignals(t *testing.T, sc *schema.Scenario, uses ...string) *schema.Scenario {
	t.Helper()
	for _, use := range uses {
		f := strings.Fields(use)
		i := slices.IndexFunc(sc.Nodes, func(n schema.Node) bool { return n.Name == f[0] })
		var reads, writes *[]string
		if plant := sc.Nodes[i].Plant; plant != nil {
			reads, writes = &plant.Actuators, &plant.Sensors
		} else {
			reads, writes = &sc.Nodes[i].Controller.Inputs, &sc.Nodes[i].Controller.Outputs
		}
		if f[1] == "reads" {
			*reads = f[2:]
		} else {
			*writes = f[2:]
		}
	}
	return sc
}

// TestDeployProblemsOnePerRule checks each rule yields its code, target and
// section, and a message naming the target with a remedy.
func TestDeployProblemsOnePerRule(t *testing.T) {
	const canBus = "buses:\n  - {name: canbus-01, members: [{node: plc, iface: can0}, {node: hmi, iface: can0}]}\n"
	cases := []struct {
		name string
		yaml string
		// signals are what withSignals gives the nodes.
		signals []string
		want    problemKey
		says    string // part of the message, when one code has several
	}{
		{
			name: "interface named like the management interface",
			yaml: "nodes:\n  - {name: n, image: img, interfaces: [{name: eth0}, {name: eth1}]}\n",
			want: problemKey{CodeInterfaceNameReserved, ProblemTarget{TargetNode, "n", "eth0"}, SectionInterfaces},
		},
		{
			name: "secret unset",
			yaml: "nodes:\n  - {name: n, image: img, env: [\"TOKEN=" + schema.RedactedSecret + "\"]}\n",
			want: problemKey{CodeSecretUnset, ProblemTarget{TargetNode, "n", "Env[TOKEN#0]"}, SectionSecrets},
		},
		{
			name:    "input also protocol fed",
			yaml:    "nodes:\n  - {name: plc, runtime: controller, controller: {script: x.py, step: 10ms}, protocols: [{protocol: modbus_tcp, role: server, config: {port: \"502\"}, signals: {setpoint: \"hr:0:output\"}}]}\n",
			signals: []string{"plc reads setpoint"},
			want:    problemKey{CodeInputAlsoProtocolFed, ProblemTarget{TargetNode, "plc", "setpoint"}, SectionSignals},
		},
		{
			name:    "signal two writers",
			yaml:    "nodes:\n  - {name: tank, runtime: plant, plant: {script: t.py, step: 10ms}}\n  - {name: twin, runtime: plant, plant: {script: t.py, step: 10ms}}\n",
			signals: []string{"tank writes level", "twin writes level"},
			want:    problemKey{CodeSignalTwoWriters, ProblemTarget{TargetNode, "twin", "level"}, SectionSignals},
		},
		{
			name: "bus too few members",
			yaml: "nodes:\n  - {name: a, image: img, interfaces: [{name: can0, can: true}]}\nbuses:\n  - {name: canbus-01, members: [{node: a, iface: can0}]}\n",
			want: problemKey{CodeBusTooFewMembers, ProblemTarget{TargetBus, "canbus-01", ""}, SectionBus},
		},
		{
			name: "canopen interface unset",
			yaml: "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}], protocols: [{protocol: canopen, role: slave, config: {node_id: \"1\"}}]}\n  - {name: hmi, image: img, interfaces: [{name: can0, can: true}]}\n" + canBus,
			want: problemKey{CodeProtocolSettingMissing, ProblemTarget{TargetNode, "plc", "iface"}, SectionProtocols},
		},
		{
			name: "canopen interface the node lacks",
			yaml: "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}, {name: can1, can: true}, {name: eth1}], protocols: [{protocol: canopen, role: slave, config: {iface: can9, node_id: \"1\"}}]}\n  - {name: hmi, image: img, interfaces: [{name: can0, can: true}]}\n" + canBus,
			want: problemKey{CodeInterfaceUnknown, ProblemTarget{TargetNode, "plc", "can9"}, SectionProtocols},
		},
		{
			name: "canopen interface that is not CAN",
			yaml: "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}, {name: can1, can: true}, {name: eth1}], protocols: [{protocol: canopen, role: slave, config: {iface: eth1, node_id: \"1\"}}]}\n  - {name: hmi, image: img, interfaces: [{name: can0, can: true}]}\n" + canBus,
			want: problemKey{CodeCanopenInterfaceOffBus, ProblemTarget{TargetNode, "plc", "eth1"}, SectionProtocols},
			says: "is not a CAN interface",
		},
		{
			name: "canopen interface of the container",
			yaml: "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}, {name: can1, can: true}, {name: eth1}], protocols: [{protocol: canopen, role: slave, config: {iface: eth0, node_id: \"1\"}}]}\n  - {name: hmi, image: img, interfaces: [{name: can0, can: true}]}\n" + canBus,
			want: problemKey{CodeCanopenInterfaceOffBus, ProblemTarget{TargetNode, "plc", "eth0"}, SectionProtocols},
		},
		{
			name: "canopen interface on no bus",
			yaml: "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}, {name: can1, can: true}, {name: eth1}], protocols: [{protocol: canopen, role: slave, config: {iface: can1, node_id: \"1\"}}]}\n  - {name: hmi, image: img, interfaces: [{name: can0, can: true}]}\n" + canBus,
			want: problemKey{CodeCanopenInterfaceOffBus, ProblemTarget{TargetNode, "plc", "can1"}, SectionProtocols},
			says: "is on no bus",
		},
		{
			name: "canopen slave without a node id",
			yaml: "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}], protocols: [{protocol: canopen, role: slave, config: {iface: can0}}]}\n  - {name: hmi, image: img, interfaces: [{name: can0, can: true}]}\n" + canBus,
			want: problemKey{CodeProtocolSettingMissing, ProblemTarget{TargetNode, "plc", "node_id"}, SectionProtocols},
		},
		{
			name: "canopen master without a node id",
			yaml: "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}], protocols: [{protocol: canopen, role: master, config: {iface: can0}}]}\n  - {name: hmi, image: img, interfaces: [{name: can0, can: true}]}\n" + canBus,
			want: problemKey{CodeProtocolSettingMissing, ProblemTarget{TargetNode, "plc", "node_id"}, SectionProtocols},
		},
		{
			name: "canopen node id out of range",
			yaml: "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}], protocols: [{protocol: canopen, role: slave, config: {iface: can0, node_id: \"128\"}}]}\n  - {name: hmi, image: img, interfaces: [{name: can0, can: true}]}\n" + canBus,
			want: problemKey{CodeProtocolSettingInvalid, ProblemTarget{TargetNode, "plc", ""}, SectionProtocols},
		},
		{
			name: "canopen node id twice on a bus",
			yaml: "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}], protocols: [{protocol: canopen, role: slave, config: {iface: can0, node_id: \"5\"}}]}\n  - {name: hmi, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}], protocols: [{protocol: canopen, role: slave, config: {iface: can0, node_id: \"5\"}}]}\n" + canBus,
			want: problemKey{CodeCanopenNodeIDDuplicate, ProblemTarget{TargetNode, "hmi", "node_id"}, SectionProtocols},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DeployProblems(withSignals(t, parseScenario(t, tc.yaml), tc.signals...), libraryProtocolTypes(t))
			if want := []problemKey{tc.want}; !reflect.DeepEqual(keysOf(got), want) {
				t.Fatalf("DeployProblems = %+v, want %+v", keysOf(got), want)
			}
			p := got[0]
			if !strings.Contains(p.Message, `"`+tc.want.Target.Name+`"`) || !strings.Contains(p.Message, tc.says) || p.Remedy == "" {
				t.Errorf("problem texts = %q / %q, want a message naming %q, saying %q, and a remedy", p.Message, p.Remedy, tc.want.Target.Name, tc.says)
			}
		})
	}
}

// TestCanopenPolledIDs checks a master is warned about each id it polls that no slave of
// its bus has, the binding's own or one an address names in place of it, once, and that
// a slave of another bus does not answer.
func TestCanopenPolledIDs(t *testing.T) {
	for name, tc := range map[string]struct {
		signals string
		want    []string // what the messages hold
	}{
		"its own id":                {`{a: "sdo:0x2000"}`, nil},
		"an id by address":          {`{a: "sdo:0x5:0x2000", b: "sdo:0x2001:output"}`, nil},
		"nothing polled":            {`{}`, nil},
		"an id nobody has":          {`{a: "sdo:9:0x2000", b: "sdo:9:0x2001:input", c: "sdo:0x2000"}`, []string{"node id 9"}},
		"the id of another bus":     {`{a: "sdo:6:0x2000"}`, []string{"node id 6"}},
		"two ids nobody has, hexed": {`{a: "sdo:0x0a:0x2000", b: "sdo:9:0x2000"}`, []string{"node id 9", "node id 10"}},
	} {
		slave := func(name, id string) string {
			return "  - {name: " + name + ", runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}], protocols: [{protocol: canopen, role: slave, config: {iface: can0, node_id: \"" + id + "\"}}]}\n"
		}
		sc := parseScenario(t, "nodes:\n"+slave("io", "5")+slave("far", "6")+
			"  - {name: spare, image: img, interfaces: [{name: can0, can: true}]}\n"+
			"  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}], protocols: [{protocol: canopen, role: master, config: {iface: can0, node_id: \"5\"}, signals: "+tc.signals+"}]}\n"+
			"buses:\n  - {name: x, members: [{node: plc, iface: can0}, {node: io, iface: can0}]}\n  - {name: y, members: [{node: far, iface: can0}, {node: spare, iface: can0}]}\n")
		got := DeployProblems(sc, libraryProtocolTypes(t))
		if len(got) != len(tc.want) {
			t.Errorf("%s: DeployProblems = %+v, want %q", name, got, tc.want)
			continue
		}
		for i, p := range got {
			if p.Code != CodeCanopenNodeIDUnknown || p.Severity() != SeverityWarning || p.Target.Name != "plc" || !strings.Contains(p.Message, tc.want[i]) {
				t.Errorf("%s: problem %d = %+v, want a warning on plc with %q", name, i, p, tc.want[i])
			}
		}
	}
}

// TestProblemSeverity checks a rule's problems block the deploy unless the rule only
// warns.
func TestProblemSeverity(t *testing.T) {
	for code, want := range map[string]Severity{
		CodeSignalUnwritten:  SeverityWarning,
		CodeSignalTwoWriters: SeverityError,
		CodeSecretUnset:      SeverityError,
	} {
		if got := (Problem{Code: code}).Severity(); got != want {
			t.Errorf("severity of %s = %v, want %v", code, got, want)
		}
	}
}

// TestLinkAddressMissing checks an end without an address opposite one that has
// it is saved and reported at deploy, unless it is a port of a switch.
func TestLinkAddressMissing(t *testing.T) {
	const router = "runtime: network, network_device: {mode: router}"
	for _, tc := range []struct{ name, a, b, bRuns, on string }{
		{"neither addressed", "", "", "image: img", ""},
		{"one subnet", "10.0.0.1/24", "10.0.0.2/24", "image: img", ""},
		{"opposite a switch", "10.0.0.1/24", "", "runtime: network, network_device: {mode: switch}", ""},
		{"b unaddressed", "10.0.0.1/24", "", "image: img", "b"},
		{"a unaddressed", "", "10.0.0.2/24", "image: img", "a"},
		{"opposite a router", "10.0.0.1/24", "", router, "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := parseScenario(t, fmt.Sprintf(`
nodes:
  - {name: a, image: img, interfaces: [{name: eth1, address: "%s"}]}
  - {name: b, %s, interfaces: [{name: eth1, address: "%s"}]}
links:
  - endpoints: [{node: a, iface: eth1}, {node: b, iface: eth1}]
`, tc.a, tc.bRuns, tc.b))
			var want []problemKey
			if tc.on != "" {
				want = []problemKey{{CodeLinkAddressMissing, ProblemTarget{TargetNode, tc.on, "eth1"}, SectionInterfaces}}
			}
			if got := keysOf(DeployProblems(sc, libraryProtocolTypes(t))); !slices.Equal(got, want) {
				t.Fatalf("DeployProblems = %+v, want %+v", got, want)
			}
		})
	}
}

// TestDeployProblemsAllAtOnce checks one scenario breaking several rules
// gets every problem, in rule order.
func TestDeployProblemsAllAtOnce(t *testing.T) {
	const y = `
nodes:
  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, env: ["API_KEY=` + schema.RedactedSecret + `"], interfaces: [{name: can0, can: true}], protocols: [{protocol: canopen, role: master, config: {iface: can0}}]}
  - {name: a, runtime: plant, plant: {script: t.py, step: 10ms}}
  - {name: b, runtime: plant, plant: {script: t.py, step: 10ms}}
buses:
  - {name: canbus-01, members: [{node: plc, iface: can0}]}
`
	sc := withSignals(t, parseScenario(t, y), "a writes level", "b writes level")
	want := []problemKey{
		{CodeSecretUnset, ProblemTarget{TargetNode, "plc", "Env[API_KEY#0]"}, SectionSecrets},
		{CodeSignalTwoWriters, ProblemTarget{TargetNode, "b", "level"}, SectionSignals},
		{CodeBusTooFewMembers, ProblemTarget{TargetBus, "canbus-01", ""}, SectionBus},
		{CodeProtocolSettingMissing, ProblemTarget{TargetNode, "plc", "node_id"}, SectionProtocols},
	}
	problems := DeployProblems(sc, libraryProtocolTypes(t))
	if got := keysOf(problems); !reflect.DeepEqual(got, want) {
		t.Fatalf("DeployProblems =\n%+v\nwant\n%+v", got, want)
	}
}

// TestDeployProblemsNoneOnAReadyScenario checks a deployable scenario has no
// problem.
func TestDeployProblemsNoneOnAReadyScenario(t *testing.T) {
	const y = `
nodes:
  - {name: tank, runtime: plant, plant: {script: t.py, step: 10ms}, interfaces: [{name: can0, can: true}]}
  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: eth1}, {name: can0, can: true}], protocols: [{protocol: canopen, role: master, config: {iface: can0, node_id: "1"}}, {protocol: goose, role: publisher, config: {iface: eth1, dst_mac: "01:0c:cd:01:00:01", appid: "0x1000", gocbref: g, dataset_ref: d}, signals: {level: "goose:0:real"}}]}
buses:
  - {name: canbus-01, members: [{node: tank, iface: can0}, {node: plc, iface: can0}]}
`
	sc := withSignals(t, parseScenario(t, y), "tank writes level", "plc reads level")
	if got := DeployProblems(sc, libraryProtocolTypes(t)); len(got) != 0 {
		t.Fatalf("DeployProblems = %+v, want none", got)
	}
}

// TestHardwareProblems checks the problems of the host's hardware name the node,
// the resource and its holder.
func TestHardwareProblems(t *testing.T) {
	got := []Problem{
		HardwareMissingProblem("gw", "uplink-a"),
		HardwareTakenProblem("ap", "radio phy1", `scenario "other"`),
	}
	want := []problemKey{
		{CodeHardwareMissing, ProblemTarget{TargetNode, "gw", "uplink-a"}, SectionGeneral},
		{CodeHardwareTaken, ProblemTarget{TargetNode, "ap", "radio phy1"}, SectionGeneral},
	}
	if !reflect.DeepEqual(keysOf(got), want) {
		t.Fatalf("problems = %+v, want %+v", keysOf(got), want)
	}
	if got[0].Message != `Node "gw": this host's hardware inventory has no "uplink-a".` ||
		got[1].Message != `Node "ap": scenario "other" already holds radio phy1.` {
		t.Errorf("messages = %q, %q", got[0].Message, got[1].Message)
	}
	if got[1].Error() != got[1].Message+" "+got[1].Remedy || got[0].Remedy == "" || got[1].Remedy == "" {
		t.Errorf("remedies = %q, %q", got[0].Remedy, got[1].Remedy)
	}
}

// TestVMImageProblems checks each vm image problem carries its rule's code,
// targets the node field that names the file, is fixed in the node's
// general section and reads as one line naming the node and the file.
func TestVMImageProblems(t *testing.T) {
	cases := []struct {
		problem Problem
		code    string
		field   string
		message string
	}{
		{VMImageMissingProblem("ws", VMImageDisk, "win.qcow2"), CodeVMImageMissing, "vm.disk", `Node "ws": disk "win.qcow2" does not exist.`},
		{VMImageMissingProblem("ws", VMImageUSB, "files/stick.img"), CodeVMImageMissing, "vm.usb_image", `Node "ws": USB image "files/stick.img" does not exist.`},
		{VMImageUnreadableProblem("rtos", VMImageKernel, "zephyr.elf", "Fix its permissions."), CodeVMImageUnreadable, "vm.disk", `Node "rtos": kernel "zephyr.elf" cannot be read.`},
		{VMImageMissingProblem("rtos", VMImageInitrd, "files/initrd.img"), CodeVMImageMissing, "vm.initrd", `Node "rtos": initrd "files/initrd.img" does not exist.`},
		{VMImageUnreadableProblem("rtos", VMImageInitrd, "initrd.img", "Fix its permissions."), CodeVMImageUnreadable, "vm.initrd", `Node "rtos": initrd "initrd.img" cannot be read.`},
		{VMImageUnusableProblem("ws", VMImageDisk, "win.vmdk", "VMware disk (vmdk)", "Convert it."), CodeVMDiskUnusable, "vm.disk", `Node "ws": disk "win.vmdk" (VMware disk (vmdk)) cannot be booted as a disk.`},
		{VMImageUnusableProblem("rtos", VMImageKernel, "disk.qcow2", "qcow2 v3", "Choose a kernel."), CodeVMKernelUnusable, "vm.disk", `Node "rtos": kernel "disk.qcow2" (qcow2 v3) is not a kernel QEMU can load.`},
		{VMImageUnusableProblem("ws", VMImageUSB, "disk.qcow2", "qcow2 v3", "Choose a raw image."), CodeVMUSBImageUnusable, "vm.usb_image", `Node "ws": USB image "disk.qcow2" (qcow2 v3) cannot be a USB stick: it is attached raw, so the guest would not see its content.`},
	}
	for _, c := range cases {
		p := c.problem
		node := "ws"
		if strings.Contains(c.message, `"rtos"`) {
			node = "rtos"
		}
		want := problemKey{c.code, ProblemTarget{TargetNode, node, c.field}, SectionGeneral}
		if got := keysOf([]Problem{p}); !reflect.DeepEqual(got[0], want) {
			t.Errorf("problem = %+v, want %+v", got[0], want)
		}
		if p.Message != c.message || p.Remedy == "" || p.Error() != p.Message+" "+p.Remedy {
			t.Errorf("texts = %q / %q, want the message %q and a remedy", p.Message, p.Remedy, c.message)
		}
	}
}
