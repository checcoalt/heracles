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

// parseScenario parses y or fails the test.
func parseScenario(t *testing.T, y string) *schema.Scenario {
	t.Helper()
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return sc
}

// TestDeployProblemsOnePerRule checks each rule yields its code, target and
// section, and a message naming the target with a remedy.
func TestDeployProblemsOnePerRule(t *testing.T) {
	const canBus = "buses:\n  - {name: canbus-01, kind: can, members: [plc, hmi]}\n"
	cases := []struct {
		name string
		yaml string
		want problemKey
	}{
		{
			name: "interface named like the management interface",
			yaml: "id: s\nnodes:\n  - {name: n, image: img, interfaces: [{name: eth0}, {name: eth1}]}\n",
			want: problemKey{CodeInterfaceNameReserved, ProblemTarget{TargetNode, "n", "eth0"}, SectionInterfaces},
		},
		{
			name: "goose without a raw socket",
			yaml: "id: s\nnodes:\n  - {name: relay, runtime: controller, controller: {script: c.py, step: 10ms}, security: {cap_add: [NET_ADMIN]}, protocols: [{protocol: goose, role: subscriber, config: {iface: eth1, dst_mac: \"01:0c:cd:01:00:01\", appid: \"0x1000\", gocbref: g, dataset_ref: d}, signals: {trip: \"goose:0:bool\"}}]}\n",
			want: problemKey{CodeGooseWithoutRawSocket, ProblemTarget{TargetNode, "relay", "security.cap_add"}, SectionContainer},
		},
		{
			name: "secret unset",
			yaml: "id: s\nnodes:\n  - {name: n, image: img, env: [\"TOKEN=" + schema.RedactedSecret + "\"]}\n",
			want: problemKey{CodeSecretUnset, ProblemTarget{TargetNode, "n", "Env[TOKEN#0]"}, SectionSecrets},
		},
		{
			name: "plant without io",
			yaml: "id: s\nnodes:\n  - {name: tank, runtime: plant, plant: {script: x.py, step: 10ms}}\n",
			want: problemKey{CodePlantWithoutIO, ProblemTarget{TargetNode, "tank", ""}, SectionPlant},
		},
		{
			name: "signal undeclared",
			yaml: "id: s\nnodes:\n  - {name: plc, runtime: controller, controller: {script: x.py, inputs: [level], step: 10ms}}\n",
			want: problemKey{CodeSignalUndeclared, ProblemTarget{TargetNode, "plc", "level"}, SectionSignals},
		},
		{
			name: "input also protocol fed",
			yaml: "id: s\nsignals: [{id: setpoint}]\nnodes:\n  - {name: plc, runtime: controller, controller: {script: x.py, inputs: [setpoint], step: 10ms}, protocols: [{protocol: modbus_tcp, role: server, config: {port: \"502\"}, signals: {setpoint: \"hr:0:output\"}}]}\n",
			want: problemKey{CodeInputAlsoProtocolFed, ProblemTarget{TargetNode, "plc", "setpoint"}, SectionSignals},
		},
		{
			name: "signal two writers",
			yaml: "id: s\nsignals: [{id: level}]\nnodes:\n  - {name: tank, runtime: plant, plant: {script: t.py, sensors: [level], step: 10ms}}\n  - {name: twin, runtime: plant, plant: {script: t.py, sensors: [level], step: 10ms}}\n",
			want: problemKey{CodeSignalTwoWriters, ProblemTarget{TargetNode, "twin", "level"}, SectionSignals},
		},
		{
			name: "bus too few members",
			yaml: "id: s\nnodes:\n  - {name: a, image: img}\nbuses:\n  - {name: canbus-01, kind: can, members: [a]}\n",
			want: problemKey{CodeBusTooFewMembers, ProblemTarget{TargetBus, "canbus-01", ""}, SectionBus},
		},
		{
			name: "canopen bus unset",
			yaml: "id: s\nnodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: slave, config: {}}]}\n  - {name: hmi, image: img}\n" + canBus,
			want: problemKey{CodeProtocolSettingMissing, ProblemTarget{TargetNode, "plc", "bus"}, SectionProtocols},
		},
		{
			name: "canopen bus unknown",
			yaml: "id: s\nnodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: slave, config: {bus: ghost}}]}\n  - {name: hmi, image: img}\n" + canBus,
			want: problemKey{CodeCanopenBusUnknown, ProblemTarget{TargetNode, "plc", ""}, SectionProtocols},
		},
		{
			name: "canopen node not on bus",
			yaml: "id: s\nnodes:\n  - {name: plc, image: img}\n  - {name: hmi, image: img}\n  - {name: rtu, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: slave, config: {bus: canbus-01}}]}\n" + canBus,
			want: problemKey{CodeCanopenNodeNotOnBus, ProblemTarget{TargetNode, "rtu", ""}, SectionProtocols},
		},
		{
			name: "canopen target unset",
			yaml: "id: s\nnodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: master, config: {bus: canbus-01}}]}\n  - {name: hmi, image: img}\n" + canBus,
			want: problemKey{CodeProtocolSettingMissing, ProblemTarget{TargetNode, "plc", "target"}, SectionProtocols},
		},
		{
			name: "canopen target self",
			yaml: "id: s\nnodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: master, config: {bus: canbus-01, target: plc}}]}\n  - {name: hmi, image: img}\n" + canBus,
			want: problemKey{CodeCanopenTargetSelf, ProblemTarget{TargetNode, "plc", ""}, SectionProtocols},
		},
		{
			name: "canopen target not on bus",
			yaml: "id: s\nnodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: canopen, role: master, config: {bus: canbus-01, target: rtu}}]}\n  - {name: hmi, image: img}\n  - {name: rtu, image: img}\n" + canBus,
			want: problemKey{CodeCanopenTargetNotOnBus, ProblemTarget{TargetNode, "plc", ""}, SectionProtocols},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DeployProblems(parseScenario(t, tc.yaml), libraryProtocolTypes(t))
			if want := []problemKey{tc.want}; !reflect.DeepEqual(keysOf(got), want) {
				t.Fatalf("DeployProblems = %+v, want %+v", keysOf(got), want)
			}
			p := got[0]
			if !strings.Contains(p.Message, `"`+tc.want.Target.Name+`"`) || p.Remedy == "" {
				t.Errorf("problem texts = %q / %q, want a message naming %q and a remedy", p.Message, p.Remedy, tc.want.Target.Name)
			}
		})
	}
}

// TestLinkAddressProblems checks a link whose ends' addresses disagree is
// saved and reported at deploy, on the end to change.
func TestLinkAddressProblems(t *testing.T) {
	const router = "runtime: network, image: img, network_device: {router: true}"
	for _, tc := range []struct{ name, a, b, bRuns, on string }{
		{"neither addressed", "", "", "image: img", ""},
		{"one subnet", "10.0.0.1/24", "10.0.0.2/24", "image: img", ""},
		{"one IPv6 subnet", "fd00::1/64", "fd00::2/64", "image: img", ""},
		{"opposite a switch", "10.0.0.1/24", "", "runtime: network, image: img, network_device: {stp: true}", ""},
		{"b unaddressed", "10.0.0.1/24", "", "image: img", "b"},
		{"a unaddressed", "", "10.0.0.2/24", "image: img", "a"},
		{"opposite a router", "10.0.0.1/24", "", router, "b"},
		{"one address", "10.0.0.1/24", "10.0.0.1/24", "image: img", "b"},
		{"two subnets", "10.0.0.1/24", "10.1.0.2/24", "image: img", "b"},
		{"two families", "10.0.0.1/24", "fd00::2/64", "image: img", "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := parseScenario(t, fmt.Sprintf(`
id: s
nodes:
  - {name: a, image: img, interfaces: [{name: eth1, address: "%s"}]}
  - {name: b, %s, interfaces: [{name: eth1, address: "%s"}]}
links:
  - endpoints: [{node: a, iface: eth1}, {node: b, iface: eth1}]
`, tc.a, tc.bRuns, tc.b))
			var want []problemKey
			if tc.on != "" {
				want = []problemKey{{CodeLinkAddressMismatch, ProblemTarget{TargetNode, tc.on, "eth1"}, SectionInterfaces}}
			}
			if got := keysOf(DeployProblems(sc, libraryProtocolTypes(t))); !slices.Equal(got, want) {
				t.Fatalf("DeployProblems = %+v, want %+v", got, want)
			}
		})
	}
}

// TestDeployProblemsAllAtOnce checks one scenario breaking several rules
// gets every problem, in rule order, and that ValidateDeployReady returns
// them all joined.
func TestDeployProblemsAllAtOnce(t *testing.T) {
	const y = `
id: s
signals: [{id: level}]
nodes:
  - {name: tank, runtime: plant, plant: {script: t.py, step: 10ms}}
  - {name: plc, runtime: controller, controller: {script: c.py, inputs: [flow], step: 10ms}, env: ["API_KEY=` + schema.RedactedSecret + `"], protocols: [{protocol: canopen, role: master, config: {bus: canbus-01}}]}
  - {name: a, runtime: plant, plant: {script: t.py, sensors: [level], step: 10ms}}
  - {name: b, runtime: plant, plant: {script: t.py, sensors: [level], step: 10ms}}
buses:
  - {name: canbus-01, kind: can, members: [plc]}
`
	sc := parseScenario(t, y)
	want := []problemKey{
		{CodeSecretUnset, ProblemTarget{TargetNode, "plc", "Env[API_KEY#0]"}, SectionSecrets},
		{CodePlantWithoutIO, ProblemTarget{TargetNode, "tank", ""}, SectionPlant},
		{CodeSignalUndeclared, ProblemTarget{TargetNode, "plc", "flow"}, SectionSignals},
		{CodeSignalTwoWriters, ProblemTarget{TargetNode, "b", "level"}, SectionSignals},
		{CodeBusTooFewMembers, ProblemTarget{TargetBus, "canbus-01", ""}, SectionBus},
		{CodeProtocolSettingMissing, ProblemTarget{TargetNode, "plc", "target"}, SectionProtocols},
	}
	problems := DeployProblems(sc, libraryProtocolTypes(t))
	if got := keysOf(problems); !reflect.DeepEqual(got, want) {
		t.Fatalf("DeployProblems =\n%+v\nwant\n%+v", got, want)
	}
	err := ValidateDeployReady(sc, libraryProtocolTypes(t))
	for _, p := range problems {
		var target Problem
		if !errors.As(err, &target) || !strings.Contains(err.Error(), p.Error()) {
			t.Errorf("ValidateDeployReady = %v, want it to carry %q", err, p.Error())
		}
	}
}

// TestDeployProblemsNoneOnAReadyScenario checks a deployable scenario has no
// problem and ValidateDeployReady accepts it.
func TestDeployProblemsNoneOnAReadyScenario(t *testing.T) {
	const y = `
id: s
signals: [{id: level}]
nodes:
  - {name: tank, runtime: plant, plant: {script: t.py, sensors: [level], step: 10ms}}
  - {name: plc, runtime: controller, controller: {script: c.py, inputs: [level], step: 10ms}, security: {cap_add: [NET_RAW]}, protocols: [{protocol: canopen, role: master, config: {bus: canbus-01, target: tank}}, {protocol: goose, role: publisher, config: {iface: eth1, dst_mac: "01:0c:cd:01:00:01", appid: "0x1000", gocbref: g, dataset_ref: d}, signals: {level: "goose:0:real"}}]}
buses:
  - {name: canbus-01, kind: can, members: [tank, plc]}
`
	sc := parseScenario(t, y)
	if got := DeployProblems(sc, libraryProtocolTypes(t)); len(got) != 0 {
		t.Fatalf("DeployProblems = %+v, want none", got)
	}
	if err := ValidateDeployReady(sc, libraryProtocolTypes(t)); err != nil {
		t.Fatalf("ValidateDeployReady: %v", err)
	}
}

// TestMissingImageProblem checks the image problem targets the image by its
// reference, with no section, and reads as one line.
func TestMissingImageProblem(t *testing.T) {
	p := MissingImageProblem("heracles/node-runner:latest")
	want := problemKey{CodeImageMissing, ProblemTarget{TargetImage, "heracles/node-runner:latest", ""}, ""}
	if got := keysOf([]Problem{p}); !reflect.DeepEqual(got[0], want) {
		t.Fatalf("MissingImageProblem = %+v, want %+v", got[0], want)
	}
	if p.Remedy != "Build the images, then deploy again." || p.Error() != p.Message+" "+p.Remedy {
		t.Fatalf("texts = %q / %q", p.Message, p.Remedy)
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

// TestReservedIfaceHolder checks which names a node's container already has:
// the loopback and Docker's interface everywhere, br0 on a switch only, the
// lent port's names on a hardware node only.
func TestReservedIfaceHolder(t *testing.T) {
	plain := schema.Node{Name: "n"}
	bridge := schema.Node{Name: "sw", NetworkDevice: &schema.NetworkDeviceConfig{}}
	router := schema.Node{Name: "r", NetworkDevice: &schema.NetworkDeviceConfig{Router: true}}
	hardware := schema.Node{Name: "hw", Hardware: &schema.HardwareSpec{}}
	for _, tc := range []struct {
		node schema.Node
		name string
		want bool
	}{
		{plain, "lo", true}, {plain, "eth0", true}, {plain, "eth1", false}, {plain, "br0", false}, {plain, "hw0", false},
		{bridge, "br0", true}, {router, "br0", false},
		{hardware, "hw0", true}, {hardware, "hwbr0", true},
	} {
		if got := reservedIfaceHolder(tc.node, tc.name); (got != "") != tc.want {
			t.Errorf("%s on %s: holder %q, want taken %v", tc.name, tc.node.Name, got, tc.want)
		}
	}
}
