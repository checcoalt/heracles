package api

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// TestRuntimeMapsAreInverses checks the two hand-authored enum maps agree in
// both directions, so there is one true mapping rather than two that could
// silently drift apart.
func TestRuntimeMapsAreInverses(t *testing.T) {
	if len(runtimeToProto) != len(protoToRuntime) {
		t.Fatalf("runtimeToProto has %d entries, protoToRuntime has %d", len(runtimeToProto), len(protoToRuntime))
	}
	for domain, wire := range runtimeToProto {
		if got := protoToRuntime[wire]; got != domain {
			t.Errorf("protoToRuntime[%v] = %v, want %v", wire, got, domain)
		}
	}
}

// TestVMTraitMapsAreInverses checks each vm launch trait map and its
// inverse agree entry for entry.
func TestVMTraitMapsAreInverses(t *testing.T) {
	checkInverse(t, "vmBootToProto", vmBootToProto, protoToVMBoot)
	checkInverse(t, "vmDiskBusToProto", vmDiskBusToProto, protoToVMDiskBus)
	checkInverse(t, "vmDisplayToProto", vmDisplayToProto, protoToVMDisplay)
	checkInverse(t, "vmAccelToProto", vmAccelToProto, protoToVMAccel)
	checkInverse(t, "vmArchToProto", vmArchToProto, protoToVMArch)
}

// checkInverse fails t unless inverse holds exactly the entries of forward,
// swapped.
func checkInverse[D, W comparable](t *testing.T, name string, forward map[D]W, inverse map[W]D) {
	t.Helper()
	if len(forward) != len(inverse) {
		t.Fatalf("%s has %d entries, its inverse %d", name, len(forward), len(inverse))
	}
	for domain, wire := range forward {
		if got := inverse[wire]; got != domain {
			t.Errorf("%s inverse[%v] = %v, want %v", name, wire, got, domain)
		}
	}
}

func TestFirmwareMapsAreInverses(t *testing.T) {
	if len(firmwareToProto) != len(protoToFirmware) {
		t.Fatalf("firmwareToProto has %d entries, protoToFirmware has %d", len(firmwareToProto), len(protoToFirmware))
	}
	for domain, wire := range firmwareToProto {
		if got := protoToFirmware[wire]; got != domain {
			t.Errorf("protoToFirmware[%v] = %v, want %v", wire, got, domain)
		}
	}
}

func TestCapabilityMapsAreInverses(t *testing.T) {
	if len(capabilityToProto) != len(protoToCapability) {
		t.Fatalf("capabilityToProto has %d entries, protoToCapability has %d", len(capabilityToProto), len(protoToCapability))
	}
	for domain, wire := range capabilityToProto {
		if got := protoToCapability[wire]; got != domain {
			t.Errorf("protoToCapability[%v] = %v, want %v", wire, got, domain)
		}
	}
}

// TestCapabilitiesRoundTrip checks CapAdd/CapDrop survive a domain -> proto
// -> domain round trip through toProtoCapabilities/fromProtoCapabilities,
// the shared conversion every capability-carrying field reuses -- including
// nil staying nil (no capabilities authored) rather than becoming an empty
// slice.
func TestCapabilitiesRoundTrip(t *testing.T) {
	caps := []schema.Capability{schema.CapabilityNetRaw, schema.CapabilitySysAdmin}
	got, err := fromProtoCapabilities(toProtoCapabilities(caps))
	if err != nil || !reflect.DeepEqual(got, caps) {
		t.Errorf("round trip = %v, want %v", got, caps)
	}
	if toProtoCapabilities(nil) != nil {
		t.Errorf("toProtoCapabilities(nil) = %v, want nil", toProtoCapabilities(nil))
	}
	if got, err := fromProtoCapabilities(nil); got != nil || err != nil {
		t.Errorf("fromProtoCapabilities(nil) = %v, %v, want nil", got, err)
	}
}

func TestHardwareKindMapsAreInverses(t *testing.T) {
	if len(hardwareKindToProto) != len(protoToHardwareKind) {
		t.Fatalf("hardwareKindToProto has %d entries, protoToHardwareKind has %d", len(hardwareKindToProto), len(protoToHardwareKind))
	}
	for domain, wire := range hardwareKindToProto {
		if got := protoToHardwareKind[wire]; got != domain {
			t.Errorf("protoToHardwareKind[%v] = %v, want %v", wire, got, domain)
		}
	}
}

func TestHardwareModeMapsAreInverses(t *testing.T) {
	if len(hardwareModeToProto) != len(protoToHardwareMode) {
		t.Fatalf("hardwareModeToProto has %d entries, protoToHardwareMode has %d", len(hardwareModeToProto), len(protoToHardwareMode))
	}
	for domain, wire := range hardwareModeToProto {
		if got := protoToHardwareMode[wire]; got != domain {
			t.Errorf("protoToHardwareMode[%v] = %v, want %v", wire, got, domain)
		}
	}
}

func TestEgressModeMapsAreInverses(t *testing.T) {
	if len(protoEgressMode) != len(domainEgressMode) {
		t.Fatalf("protoEgressMode has %d entries, domainEgressMode has %d", len(protoEgressMode), len(domainEgressMode))
	}
	for domain, wire := range protoEgressMode {
		if got := domainEgressMode[wire]; got != domain {
			t.Errorf("domainEgressMode[%v] = %v, want %v", wire, got, domain)
		}
	}
}

// TestUnknownWireValuesAreRefused checks a value this build does not know is
// an error naming it, never another value in its place.
func TestUnknownWireValuesAreRefused(t *testing.T) {
	for want, convert := range map[string]func() error{
		"unknown egress mode 99": func() error {
			_, err := fromProtoEgress(&heraclesv1.Egress{Mode: 99})
			return err
		},
		"unknown capability 9999": func() error {
			_, err := fromProtoContainerSecurity(&heraclesv1.ContainerSecurity{CapAdd: []heraclesv1.Capability{9999}})
			return err
		},
		"unknown radio role 99": func() error {
			_, err := fromProtoRadio(&heraclesv1.Radio{Role: 99})
			return err
		},
		"unknown radio role RADIO_ROLE_UNSPECIFIED": func() error {
			_, err := fromProtoRadio(&heraclesv1.Radio{})
			return err
		},
		"unknown EAP method 99": func() error {
			_, err := fromProtoEnterpriseSecurity(&heraclesv1.EnterpriseSecurity{EapMethod: 99})
			return err
		},
		"unknown hardware mode 99": func() error {
			_, err := fromProtoHardwareSpec(&heraclesv1.HardwareSpec{Kind: heraclesv1.HardwareKind_HARDWARE_KIND_ETHERNET, Mode: 99})
			return err
		},
	} {
		if err := convert(); err == nil || err.Error() != want {
			t.Errorf("error = %v, want %q", err, want)
		}
	}
	if got, err := fromProtoEgress(&heraclesv1.Egress{}); err != nil || got.Mode != "" {
		t.Errorf("an unspecified egress mode = %+v, %v, want it left empty", got, err)
	}
}

// TestUnsetAndZeroDiffer checks a process cap and a VRRP preemption left out
// keep their defaults, and an explicit 0 or false crosses the API.
func TestUnsetAndZeroDiffer(t *testing.T) {
	zero := int64(0)
	for _, limit := range []*int64{nil, &zero} {
		got, err := fromProtoContainerSecurity(toProtoContainerSecurity(&schema.ContainerSecurity{PidsLimit: limit}))
		if err != nil || !reflect.DeepEqual(got.PidsLimit, limit) {
			t.Errorf("pids limit = %v, %v, want %v", got.PidsLimit, err, limit)
		}
	}
	routing := func(v *heraclesv1.VrrpInstance) bool {
		return fromProtoRouting(&heraclesv1.RoutingConfig{Vrrp: []*heraclesv1.VrrpInstance{v}}).VRRP[0].Preempt
	}
	off := false
	if !routing(&heraclesv1.VrrpInstance{}) || routing(&heraclesv1.VrrpInstance{Preempt: &off}) {
		t.Error("preempt: want on when left out and off when set to false")
	}
}

// TestNodeRoundTrip checks one node of each runtime kind survives a
// domain -> proto -> domain round trip unchanged.
func TestNodeRoundTrip(t *testing.T) {
	cases := []schema.Node{
		{ID: "0b5c2f9e-3d7a", Name: "img", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}, Cmd: []string{"sh"}, Env: []string{"X=1"}},
		{
			Name: "plant", Runtime: schema.RuntimePlant,
			Plant: &schema.Plant{Script: "tank.py", Sensors: []string{"level"}, Actuators: []string{"valve"}, Step: 10 * time.Millisecond},
		},
		{
			Name: "ctrl", Runtime: schema.RuntimeController,
			Controller: &schema.Controller{Script: "logic.py", Inputs: []string{"level"}, Outputs: []string{"valve"}, Step: 100 * time.Millisecond},
		},
		{Name: "net", Runtime: schema.RuntimeNetwork},
		{
			Name: "vm", Runtime: schema.RuntimeVM,
			VM: &schema.VMSource{Disk: "win10.qcow2", DiskBus: schema.VMDiskBusSATA, Display: schema.VMDisplayGraphical, CPU: 2, MemoryMiB: 4096, Firmware: schema.FirmwareUEFI, NIC: "e1000", Ready: schema.VMReady{Port: 3389}},
		},
		{
			Name: "build", Runtime: schema.RuntimeImage,
			Image: &schema.ImageSource{Build: &schema.ImageBuild{Dockerfile: "FROM python:3.12\nRUN pip install x\n"}},
		},
		{
			Name: "packages", Runtime: schema.RuntimeController,
			Controller: &schema.Controller{Script: "logic.py", Step: time.Second},
			Image:      &schema.ImageSource{Packages: &schema.ImagePackages{Apt: []string{"curl"}}},
			Protocols: []schema.ProtocolBinding{
				{Protocol: "modbus_tcp", Role: "server", Config: map[string]string{"port": "502"}, Signals: map[string]string{"level": "hr:0"}},
			},
		},
		{
			Name: "ap", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"},
			Interfaces: []schema.Interface{
				{
					Name: "wlan0", Radio: &schema.Radio{Role: schema.RadioRoleAP, SSID: "net", FrequencyMHz: 2412,
						Security: schema.RadioSecurity{Mode: schema.SecurityOpen}},
				},
			},
		},
		{
			// A node with two radios (e.g. a repeater: a station radio to the
			// backhaul, an ap radio to the field) round trips both, in order.
			Name: "repeater", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"},
			Interfaces: []schema.Interface{
				{
					Name: "wlan0", Radio: &schema.Radio{Role: schema.RadioRoleStation, SSID: "backhaul", FrequencyMHz: 2412,
						Security: schema.RadioSecurity{Mode: schema.SecurityOpen}},
				},
				{
					Name: "wlan1", Radio: &schema.Radio{Role: schema.RadioRoleAP, SSID: "field", FrequencyMHz: 5180, Bridge: "hwbr0",
						Security: schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "fieldpass1"}},
				},
			},
		},
		{
			// A monitor radio carries no ssid/security -- see
			// docs/issues/radio-monitor-mode.md -- and must round-trip as such.
			Name: "sniffer", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"},
			Interfaces: []schema.Interface{
				{
					Name: "wlan0", Radio: &schema.Radio{Role: schema.RadioRoleMonitor, FrequencyMHz: 2437,
						Security: schema.RadioSecurity{Mode: schema.SecurityOpen}},
				},
			},
		},
		{
			Name: "hw-wired", Runtime: schema.RuntimeHardware,
			Hardware: &schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: "uplink-a", Mode: schema.HardwareModeMacvlan},
		},
		{
			// A real radio names the host port it claims, on an ordinary node.
			Name: "maint-router", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"},
			Interfaces: []schema.Interface{
				{
					Name: "wlan0", Address: "10.30.2.1/24", Radio: &schema.Radio{Port: "lab-radio", Role: schema.RadioRoleAP, SSID: "plant-wifi", FrequencyMHz: 2437,
						Security: schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "labpass1"}},
				},
			},
		},
		{
			Name: "kali", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "kalilinux/kali-rolling:latest"},
			UI: &schema.NodeUI{Icon: "Terminal", Label: "Kali Attacker"}, Category: "attack",
		},
	}

	for _, want := range cases {
		t.Run(want.Name, func(t *testing.T) {
			got, err := fromProtoNode(toProtoNode(want))
			if err != nil {
				t.Fatalf("round trip: %v", err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("round trip = %+v, want %+v", got, want)
			}
		})
	}
}

// TestNodeRoundTripUnknownRuntime checks a client-supplied out-of-range
// runtime enum value is rejected rather than silently zero-valued.
func TestNodeRoundTripUnknownRuntime(t *testing.T) {
	_, err := fromProtoNode(&heraclesv1.Node{Name: "x", Runtime: heraclesv1.Runtime(99)})
	if err == nil {
		t.Fatal("fromProtoNode with an unknown runtime should error")
	}
}

// TestNodeRoundTripUnknownHardwareKind checks a client-supplied out-of-range
// hardware kind enum value is rejected rather than silently becoming the
// empty HardwareKind -- the same guard TestNodeRoundTripUnknownRuntime pins
// for the runtime enum.
func TestNodeRoundTripUnknownHardwareKind(t *testing.T) {
	_, err := fromProtoNode(&heraclesv1.Node{
		Name:     "x",
		Runtime:  heraclesv1.Runtime_RUNTIME_HARDWARE,
		Hardware: &heraclesv1.HardwareSpec{Kind: heraclesv1.HardwareKind(99)},
	})
	if err == nil {
		t.Fatal("fromProtoNode with an unknown hardware kind should error")
	}
}

// TestNodeRoundTripUnknownHardwareMode checks the same for an out-of-range
// hardware mode value that is not HARDWARE_MODE_UNSPECIFIED (the one
// zero-valued mode fromProtoHardwareSpec must accept, since it is what an
// omitted mode legitimately sends).
func TestNodeRoundTripUnknownHardwareMode(t *testing.T) {
	_, err := fromProtoNode(&heraclesv1.Node{
		Name:    "x",
		Runtime: heraclesv1.Runtime_RUNTIME_HARDWARE,
		Hardware: &heraclesv1.HardwareSpec{
			Kind: heraclesv1.HardwareKind_HARDWARE_KIND_ETHERNET,
			Mode: heraclesv1.HardwareMode(99),
		},
	})
	if err == nil {
		t.Fatal("fromProtoNode with an unknown hardware mode should error")
	}
}

// TestNodeRoundTripHardwareModeUnspecified checks HARDWARE_MODE_UNSPECIFIED
// itself decodes cleanly to the empty HardwareMode, not an error: validation
// reads an omitted mode as macvlan, so the wire must not invent one.
func TestNodeRoundTripHardwareModeUnspecified(t *testing.T) {
	got, err := fromProtoNode(&heraclesv1.Node{
		Name:    "x",
		Runtime: heraclesv1.Runtime_RUNTIME_HARDWARE,
		Hardware: &heraclesv1.HardwareSpec{
			Kind: heraclesv1.HardwareKind_HARDWARE_KIND_ETHERNET,
			Mode: heraclesv1.HardwareMode_HARDWARE_MODE_UNSPECIFIED,
		},
	})
	if err != nil {
		t.Fatalf("fromProtoNode with HARDWARE_MODE_UNSPECIFIED: %v", err)
	}
	if got.Hardware == nil || got.Hardware.Mode != "" {
		t.Fatalf("Hardware.Mode = %+v, want the empty HardwareMode", got.Hardware)
	}
}

// TestLinkRoundTrip checks a wired link's endpoints survive a domain ->
// proto -> domain round trip unchanged.
func TestLinkRoundTrip(t *testing.T) {
	want := schema.Link{
		A: schema.Endpoint{Node: "a", Iface: "eth0"},
		B: schema.Endpoint{Node: "b", Iface: "eth0"},
	}
	got := fromProtoLink(toProtoLink(want))
	if got.A != want.A || got.B != want.B {
		t.Fatalf("Link = %+v, want %+v", got, want)
	}
}

// TestLinkRoundTripRadio checks a wireless link's endpoints (naming two
// wireless interfaces) survive a domain -> proto -> domain round trip
// unchanged. The radio's own parameters (channel, security) live on the
// node's interface, not the link -- see TestNodeRoundTrip's "ap"/"repeater"
// cases for those.
func TestLinkRoundTripRadio(t *testing.T) {
	want := schema.Link{
		A: schema.Endpoint{Node: "ap", Iface: "wlan0"},
		B: schema.Endpoint{Node: "sta", Iface: "wlan0"},
	}
	got := fromProtoLink(toProtoLink(want))
	if got.A != want.A || got.B != want.B {
		t.Fatalf("Link = %+v, want %+v", got, want)
	}
}

// The three tests below are the exhaustive counterpart to the example-based
// ones above. Each pairs a fixture in which *every* field carries a non-zero
// value with a full-equality round trip, so a field the wire contract declares
// but one translation direction forgets cannot survive the gate: the fixture
// check fails as soon as a field is added, and populating it to fix that is
// exactly what makes the round trip exercise the new translation.

// TestNodeRoundTripIsLossless checks every field of a node survives a
// domain -> proto -> domain round trip.
//
// A node needs several fixtures rather than one because three of the wire
// messages are oneofs -- an image is a ref or a build or a package set, a build
// is a Dockerfile or a base, a plant is a script or an FMU or a device -- so a
// single value carrying every field at once is not representable on the wire
// by design.
// TestNodeVariantsCoverEveryField is what keeps the set exhaustive.
func TestNodeRoundTripIsLossless(t *testing.T) {
	for _, want := range fullNodeVariants() {
		t.Run(want.Name, func(t *testing.T) {
			got, err := fromProtoNode(toProtoNode(want))
			if err != nil {
				t.Fatalf("round trip: %v", err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("round trip = %+v, want %+v", got, want)
			}
		})
	}
}

// TestNodeVariantsCoverEveryField checks the fixtures above, taken together,
// leave no field of a node at its zero value. It is what makes adding a field
// to the wire contract break this package: the new field starts out set by no
// fixture, this fails, and populating it is what makes the round trip exercise
// the new translation in both directions.
func TestNodeVariantsCoverEveryField(t *testing.T) {
	variants := fullNodeVariants()
	uncovered := zeroFields(variants[0])
	for _, v := range variants[1:] {
		uncovered = intersect(uncovered, zeroFields(v))
	}
	for _, path := range uncovered {
		t.Errorf("no node fixture sets %s", path)
	}
}

// TestLinkRoundTripIsLossless checks every authored field of a link survives a
// domain -> proto -> domain round trip. Wireless is not authored: validation
// derives it from the endpoints' interfaces, so it never crosses the wire.
func TestLinkRoundTripIsLossless(t *testing.T) {
	want := fullLink()
	probe := want
	probe.Wireless = true
	assertNoZeroFields(t, probe)
	if got := fromProtoLink(toProtoLink(want)); !reflect.DeepEqual(want, got) {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}

// TestSignalRoundTripIsLossless checks every field of a signal survives a
// domain -> proto -> domain round trip.
func TestSignalRoundTripIsLossless(t *testing.T) {
	want := schema.Signal{ID: "level"}
	assertNoZeroFields(t, want)
	if got := fromProtoSignal(toProtoSignal(want)); !reflect.DeepEqual(want, got) {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}

// fullNodeVariants builds the smallest set of nodes that between them set every
// field to a non-zero value: one per branch of the image oneof, with the nested
// build and plant oneofs spread across them. Each is deliberately not a *valid*
// node -- no real one carries a plant, a controller and a VM at once -- because
// these converters translate fields and validate nothing: what matters here is
// only that every field has a value to lose.
func fullNodeVariants() []schema.Node {
	ref := baseFullNode("ref")
	ref.Image = &schema.ImageSource{Ref: "alpine:3.20"}
	ref.Plant.Script = "tank.py"

	dockerfile := baseFullNode("build-dockerfile")
	dockerfile.Image = &schema.ImageSource{Build: &schema.ImageBuild{
		Dockerfile: "FROM alpine:3.20\nRUN pip install pymodbus\n",
	}}
	dockerfile.Plant.FMU = "tank.fmu"

	packages := baseFullNode("packages")
	packages.Image = &schema.ImageSource{
		Packages: &schema.ImagePackages{Base: "debian:12", Apt: []string{"curl"}, Pip: []string{"scapy"}},
	}
	packages.Plant.Device = "mcu-a"

	return []schema.Node{ref, dockerfile, packages}
}

// baseFullNode sets every node field that is not part of a oneof; the caller
// fills Image and the plant's source.
func baseFullNode(name string) schema.Node {
	pidsLimit := int64(256)
	allowNewPrivileges := true
	return schema.Node{
		ID:             "id-" + name,
		Name:           name,
		Type:           "library_type",
		Configured:     []string{"env", "cmd"},
		Runtime:        schema.RuntimeController,
		Cmd:            []string{"sh", "-c", "true"},
		Script:         "files/switch.sh",
		NetworkDevice:  fullOrchestrationNetworkDevice(),
		Env:            []string{"LEVEL=debug"},
		Binds:          []string{"/srv/data:/data:ro"},
		PublishedPorts: []string{"8080:80/tcp"},
		Plant: &schema.Plant{
			Sensors:   []string{"level"},
			Actuators: []string{"valve"},
			Step:      10 * time.Millisecond,
		},
		Controller: &schema.Controller{
			Script:  "logic.py",
			Inputs:  []string{"level"},
			Outputs: []string{"valve"},
			Step:    100 * time.Millisecond,
		},
		VM: &schema.VMSource{
			Disk: "win10.qcow2", CPU: 2, MemoryMiB: 4096,
			Firmware: schema.FirmwareUEFI, NIC: "e1000", Ready: schema.VMReady{Port: 3389},
			USBImage: "payload.img", Boot: schema.VMBootKernel, KernelArgs: "console=ttyS0",
			Initrd:  "files/boot/initramfs.cpio.gz",
			DiskBus: schema.VMDiskBusSATA, Display: schema.VMDisplayGraphical,
			Accel: schema.VMAccelEmulated, CPUModel: "qemu32,+nx", Arch: schema.VMArchI386,
		},
		OpenPLC: &schema.OpenPLCSource{
			Program: "files/program.zip",
			IO:      map[string]string{"level": "%ID0", "inflow": "%QD0"},
			Inputs:  []string{"level"},
			Outputs: []string{"inflow"},
			Step:    100 * time.Millisecond,
		},
		Hardware: &schema.HardwareSpec{
			Kind: schema.HardwareKindEthernet,
			Port: "uplink-a",
			Mode: schema.HardwareModeMacvlan,
		},
		Protocols: []schema.ProtocolBinding{{
			Protocol: "modbus_tcp",
			Role:     "server",
			Config:   map[string]string{"port": "502"},
			Signals:  map[string]string{"level": "hr:0"},
		}},
		UI: &schema.NodeUI{Icon: "Terminal", Label: "Full", Description: "every field set"},
		Interfaces: []schema.Interface{{
			Name: "wlan0", Address: "10.0.0.5/24", MAC: "02:00:00:00:00:05",
			Radio: &schema.Radio{
				Port: "lab-radio", Role: schema.RadioRoleAP, SSID: "plant-wifi",
				FrequencyMHz: 2412,
				Security: schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "labpass1", Pmf: true, Enterprise: &schema.EnterpriseSecurity{
					RadiusServerAddr: "10.0.0.9:1812", RadiusSharedSecret: "s3cr3t", EAPMethod: schema.EAPMethodTLS, Identity: "device1", Password: "device-pass",
					ClientCert: "-----BEGIN CERTIFICATE-----\nclient\n-----END CERTIFICATE-----\n",
					ClientKey:  "-----BEGIN PRIVATE KEY-----\nkey\n-----END PRIVATE KEY-----\n",
					CACert:     "-----BEGIN CERTIFICATE-----\nca\n-----END CERTIFICATE-----\n",
				}},
				Bridge:       "hwbr0",
				HiddenSSID:   true,
				MACAllowlist: []string{"aa:bb:cc:dd:ee:01"},
				MACDenylist:  []string{"aa:bb:cc:dd:ee:02"},
			},
		}},
		Gateway:   "10.0.0.1",
		Category:  "attack",
		Resources: &schema.Resources{CPU: 1.5, MemoryMiB: 512, CPUSet: "0-1"},
		URL:       "http://localhost:3000",
		Security: &schema.ContainerSecurity{
			User:               "1000:1000",
			ReadonlyRootfs:     true,
			SecurityOpt:        []string{"no-new-privileges:true"},
			PidsLimit:          &pidsLimit,
			CapAdd:             []schema.Capability{schema.CapabilityNetAdmin},
			UsernsMode:         "host",
			AllowNewPrivileges: &allowNewPrivileges,
		},
		Egress:   &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"api.example.com:443"}},
		Resolver: "1.1.1.1",
		Actor:    true,
		ModelProviders: []schema.ModelProvider{
			{Name: "cloud", BaseURL: "https://api.example.com/v1", Model: "big", APIKey: "k", ExportKey: true, AllowInsecureHTTP: true},
			{Name: "local", BaseURL: "http://localhost:11434/v1", Model: "small"},
		},
		SeedFiles: []schema.SeedFile{{Src: "files/notebook.md", Dst: "/home/agent/notebook.md"}},
		Proxy:     &schema.ProxyConfig{Upstream: "github.com", Ports: []int{443, 22}},
		DNS:       &schema.DNSConfig{Records: map[string]string{"github.com": "proxy-github"}},
	}
}

// fullOrchestrationNetworkDevice builds a NetworkDeviceConfig with every
// field group set to a non-zero value, for baseFullNode's exhaustiveness
// check.
func fullOrchestrationNetworkDevice() *schema.NetworkDeviceConfig {
	return &schema.NetworkDeviceConfig{
		Vlans: []schema.VlanRule{
			{Iface: "eth2", Mode: "trunk", VlanIDs: []int{10, 20}, Addresses: []schema.VlanAddress{
				{VlanID: 10, Address: "10.0.10.1/24"},
				{VlanID: 20, Address: "10.0.20.1/24"},
			}},
			{Iface: "eth1", Mode: "access", VlanIDs: []int{10}},
		},
		STP:     true,
		Mirrors: []schema.MirrorRule{{From: "eth1", To: "eth2", Direction: schema.MirrorEgress}},
		Router:  true,
		Routes:  []schema.RouteRule{{Destination: "10.0.0.0/24", Via: "10.0.1.1"}},
		NAT:     "eth0",
		Dnat:    []schema.DnatRule{{Port: 8080, DestIP: "10.0.1.5", DestPort: 80}},
		ForwardAllow: []schema.ForwardAllowRule{
			{InIface: "eth1", OutIface: "eth0", Protocol: "tcp", SrcIP: "10.0.1.0/24", DstIP: "10.0.2.5", DstPort: 502, SrcMAC: "aa:bb:cc:dd:ee:ff"},
		},
		RateLimit: []schema.RateLimitRule{{Iface: "eth1", Rate: "1mbit"}},
		Firewall:  true,
		LogDrops:  true,
		VPN: &schema.VpnConfig{
			ListenPort: 51820,
			Address:    "10.9.0.1/24",
			PrivateKey: "privkey",
			Peers: []schema.WireguardPeer{
				{PublicKey: "pubkey", AllowedIPs: "10.9.0.2/32", Endpoint: "1.2.3.4:51820", PersistentKeepalive: 25},
			},
		},
		Routing: &schema.RoutingConfig{
			RouterID: "1.1.1.1",
			OSPF: &schema.OSPFConfig{
				Interfaces: []schema.OSPFInterface{
					{Iface: "eth1", Area: "0.0.0.0", Cost: 10, Passive: true, Network: "point-to-point"},
				},
				Auth:         &schema.OSPFAuth{KeyID: 1, Key: "s3cret"},
				Redistribute: []schema.RouteSource{"connected", "bgp"},
			},
			OSPF6: &schema.OSPF6Config{
				Interfaces: []schema.OSPFInterface{
					{Iface: "eth2", Area: "0", Cost: 5, Passive: true, Network: "point-to-point"},
				},
				Auth:         &schema.OSPF6Auth{KeyID: 7, Algorithm: "hmac-sha-256", Key: "s3cret"},
				Redistribute: []schema.RouteSource{"ripng"},
			},
			RIP: &schema.RIPConfig{
				Interfaces:   []schema.RIPInterface{{Iface: "eth3", Passive: true}},
				Auth:         &schema.PasswordAuth{Mode: "md5", Key: "s3cret"},
				Redistribute: []schema.RouteSource{"ospf"},
			},
			RIPng: &schema.RIPngConfig{
				Interfaces:   []schema.RIPngInterface{{Iface: "eth3"}},
				Redistribute: []schema.RouteSource{"ospf6"},
			},
			ISIS: &schema.ISISConfig{
				NET:          "49.0001.0000.0000.0001.00",
				Level:        "level-2",
				Interfaces:   []schema.ISISInterface{{Iface: "eth4", Metric: 20, Passive: true, Network: "point-to-point"}},
				Auth:         &schema.PasswordAuth{Mode: "text", Key: "s3cret"},
				Redistribute: []schema.RouteSource{"static"},
			},
			BGP: &schema.BGPConfig{
				ASN: 65001,
				Neighbors: []schema.BGPNeighbor{{
					Address: "10.0.12.2", RemoteASN: 65002, Password: "s3cret",
					PrefixesIn: []string{"10.0.9.0/24"}, PrefixesOut: []string{"10.0.1.0/24"}, MaxPrefix: 10,
				}},
				Networks:     []string{"10.0.1.0/24"},
				Redistribute: []schema.RouteSource{"ospf"},
			},
			VRRP: []schema.VRRPInstance{{
				Iface: "eth5", VRID: 10, VirtualIPs: []string{"10.0.5.254/24", "fd00:5::fe/64"},
				Priority: 200, Preempt: true, Version: 3,
			}},
		},
		CustomLines: []string{"echo custom"},
	}
}

// fullLink builds a link with every field set to a non-zero value. Like
// fullNode it is not a valid link -- a real wireless link carries no
// conditioning -- because the converters validate nothing. Wireless is
// derived by validation, never on the wire, so it stays false.
func fullLink() schema.Link {
	return schema.Link{
		A:    schema.Endpoint{Node: "a", Iface: "eth0"},
		B:    schema.Endpoint{Node: "b", Iface: "eth1"},
		AToB: schema.Conditioning{Delay: 20 * time.Millisecond, Jitter: time.Millisecond, LossPercent: 1.5, CorruptPercent: 0.1, RateBitsPerSec: 1_000_000},
		BToA: schema.Conditioning{Delay: 300 * time.Millisecond, Jitter: 5 * time.Millisecond, LossPercent: 50, CorruptPercent: 2, RateBitsPerSec: 64_000},
	}
}

// assertNoZeroFields fails if any exported field of v is left at its zero
// value. It suits a type with no oneof, where one fixture can set everything.
func assertNoZeroFields(t *testing.T, v any) {
	t.Helper()
	for _, path := range zeroFields(v) {
		t.Errorf("%s is at its zero value", path)
	}
}

// zeroFields walks v and returns the path of every exported field left at its
// zero value: a nil pointer, an empty slice or map, or a zero scalar. It is
// what turns the round-trip tests from example-based into exhaustive -- a round
// trip only proves a field survives if the fixture set it in the first place.
//
// A nil pointer or empty collection is reported without descending into it, so
// a whole subtree left unset surfaces as its own root. Fixing that reveals the
// level below on the next run, until nothing is left unset.
func zeroFields(v any) []string {
	var out []string
	var walk func(rv reflect.Value, path string)
	walk = func(rv reflect.Value, path string) {
		switch rv.Kind() {
		case reflect.Pointer:
			if rv.IsNil() {
				out = append(out, path)
				return
			}
			walk(rv.Elem(), path)
		case reflect.Struct:
			for i := range rv.NumField() {
				if field := rv.Type().Field(i); field.IsExported() {
					walk(rv.Field(i), path+"."+field.Name)
				}
			}
		case reflect.Slice:
			if rv.Len() == 0 {
				out = append(out, path)
				return
			}
			walk(rv.Index(0), path+"[0]")
		case reflect.Map:
			if rv.Len() == 0 {
				out = append(out, path)
				return
			}
			key := rv.MapKeys()[0]
			walk(rv.MapIndex(key), fmt.Sprintf("%s[%v]", path, key.Interface()))
		default:
			if rv.IsZero() {
				out = append(out, path)
			}
		}
	}
	walk(reflect.ValueOf(v), reflect.TypeOf(v).Name())
	return out
}

// intersect returns the paths present in both a and b, so folding it over a set
// of fixtures leaves the fields none of them sets.
func intersect(a, b []string) []string {
	inB := make(map[string]bool, len(b))
	for _, path := range b {
		inB[path] = true
	}
	var out []string
	for _, path := range a {
		if inB[path] {
			out = append(out, path)
		}
	}
	return out
}

// TestDNSEmptyZoneRoundTrip checks an empty zone stays a present, empty block
// through the wire, distinct from no block at all -- the backend reads the
// first as a dns node answering NXDOMAIN for everything, the second as a
// node that is not a dns server.
func TestDNSEmptyZoneRoundTrip(t *testing.T) {
	if got := fromProtoDNS(toProtoDNS(&schema.DNSConfig{})); got == nil || len(got.Records) != 0 {
		t.Fatalf("empty zone round trip = %+v, want a present, empty block", got)
	}
	if got := fromProtoDNS(toProtoDNS(nil)); got != nil {
		t.Fatalf("absent block round trip = %+v, want nil", got)
	}
}

// TestShapeGeometryMapsAreInverses checks the domain and wire shape
// geometries map one to one, so neither direction can drift from the other.
func TestShapeGeometryMapsAreInverses(t *testing.T) {
	if len(shapeGeometryToProto) != len(protoToShapeGeometry) {
		t.Fatalf("shapeGeometryToProto has %d entries, protoToShapeGeometry has %d", len(shapeGeometryToProto), len(protoToShapeGeometry))
	}
	for domain, wire := range shapeGeometryToProto {
		if got := protoToShapeGeometry[wire]; got != domain {
			t.Errorf("protoToShapeGeometry[%v] = %v, want %v", wire, got, domain)
		}
	}
}

// TestEnterpriseSecurityUnspecifiedMethodReadsAsNone checks an access
// point's block, which has no EAP method, reads back without one instead of
// gaining a default.
func TestEnterpriseSecurityUnspecifiedMethodReadsAsNone(t *testing.T) {
	ap := &schema.EnterpriseSecurity{RadiusServerAddr: "10.0.0.9:1812", RadiusSharedSecret: "s3cr3t"}
	if got, err := fromProtoEnterpriseSecurity(toProtoEnterpriseSecurity(ap)); err != nil || !reflect.DeepEqual(got, ap) {
		t.Fatalf("round trip = %+v, %v, want %+v", got, err, ap)
	}
}

// TestFromProtoVMSourceUnspecifiedTraitsStayEmpty checks an UNSPECIFIED
// launch trait becomes the empty value validation defaults, and an empty one
// goes back out as UNSPECIFIED.
func TestFromProtoVMSourceUnspecifiedTraitsStayEmpty(t *testing.T) {
	got, err := fromProtoVMSource(&heraclesv1.VmSource{Disk: "d.qcow2", Firmware: heraclesv1.Firmware_FIRMWARE_BIOS})
	if err != nil {
		t.Fatalf("fromProtoVMSource: %v", err)
	}
	if got.Boot != "" || got.DiskBus != "" || got.Display != "" || got.Accel != "" || got.Arch != "" {
		t.Errorf("traits = %+v, want all empty", got)
	}
	back := toProtoVMSource(got)
	if back.GetBoot() != 0 || back.GetDiskBus() != 0 || back.GetDisplay() != 0 || back.GetAccel() != 0 || back.GetArch() != 0 {
		t.Errorf("wire traits = %v, want all UNSPECIFIED", back)
	}
}

// TestFromProtoVMSourceRefusesUnknownTraits checks a trait value outside its
// enum is an error naming the trait.
func TestFromProtoVMSourceRefusesUnknownTraits(t *testing.T) {
	cases := map[string]func(*heraclesv1.VmSource){
		"boot":     func(v *heraclesv1.VmSource) { v.Boot = 99 },
		"disk bus": func(v *heraclesv1.VmSource) { v.DiskBus = 99 },
		"display":  func(v *heraclesv1.VmSource) { v.Display = 99 },
		"accel":    func(v *heraclesv1.VmSource) { v.Accel = 99 },
		"arch":     func(v *heraclesv1.VmSource) { v.Arch = 99 },
		"firmware": func(v *heraclesv1.VmSource) { v.Firmware = 99 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			v := &heraclesv1.VmSource{Disk: "d.qcow2", Firmware: heraclesv1.Firmware_FIRMWARE_BIOS}
			mutate(v)
			if _, err := fromProtoVMSource(v); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("err = %v, want one naming %q", err, name)
			}
		})
	}
}

// TestAnchorSideMapsAreInverses checks the domain and wire anchor sides map
// one to one, so neither direction can drift from the other.
func TestAnchorSideMapsAreInverses(t *testing.T) {
	if len(anchorSideToProto) != len(protoToAnchorSide) {
		t.Fatalf("anchorSideToProto has %d entries, protoToAnchorSide has %d", len(anchorSideToProto), len(protoToAnchorSide))
	}
	for domain, wire := range anchorSideToProto {
		if got := protoToAnchorSide[wire]; got != domain {
			t.Errorf("protoToAnchorSide[%v] = %v, want %v", wire, got, domain)
		}
	}
}

// TestAnnotationRoundTripsAnchorsLockedDashedAndAlt checks the fields the
// canvas editor added cross the wire both ways on every kind that has them,
// and that an annotation without them stays without.
func TestAnnotationRoundTripsAnchorsLockedDashedAndAlt(t *testing.T) {
	cases := []schema.Annotation{
		{
			ID: "a1", Kind: schema.AnnotationKindArrow, X1: 1, Y1: 2, X2: 3, Y2: 4, Locked: true,
			StartAnchor: &schema.AnnotationAnchor{Node: "plc", Side: schema.AnchorSideRight},
			EndAnchor:   &schema.AnnotationAnchor{Node: "hmi", Side: schema.AnchorSideBottom},
		},
		{ID: "a1b", Kind: schema.AnnotationKindArrow, EndAnchor: &schema.AnnotationAnchor{Node: "hmi", Side: schema.AnchorSideTop}},
		{ID: "a1c", Kind: schema.AnnotationKindArrow, X1: 1},
		{ID: "a2", Kind: schema.AnnotationKindBoundary, Locked: true},
		{ID: "a3", Kind: schema.AnnotationKindZone, Dashed: true, Locked: true},
		{ID: "a4", Kind: schema.AnnotationKindSubnetLabel, Locked: true},
		{ID: "a5", Kind: schema.AnnotationKindText, Locked: true},
		{ID: "a6", Kind: schema.AnnotationKindImage, Path: "files/p.png", Alt: "the pump room", Locked: true},
		{ID: "a7", Kind: schema.AnnotationKindShape, Geometry: schema.ShapeGeometryEllipse, Locked: true},
	}
	for _, want := range cases {
		got, err := fromProtoAnnotation(toProtoAnnotation(want))
		if err != nil {
			t.Fatalf("%s: fromProtoAnnotation: %v", want.ID, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: round trip = %+v, want %+v", want.ID, got, want)
		}
	}
}

// TestAnnotationAnchorUnspecifiedSideIsInvalid checks an anchor whose side
// is left unset is refused on either end of an arrow.
func TestAnnotationAnchorUnspecifiedSideIsInvalid(t *testing.T) {
	anchor := &heraclesv1.AnnotationAnchor{Node: "plc"}
	for name, arrow := range map[string]*heraclesv1.ArrowAnnotation{
		"start anchor": {Id: "a1", StartAnchor: anchor},
		"end anchor":   {Id: "a1", EndAnchor: anchor},
	} {
		_, err := fromProtoAnnotation(&heraclesv1.Annotation{Shape: &heraclesv1.Annotation_Arrow{Arrow: arrow}})
		if err == nil || !strings.Contains(err.Error(), name+": unknown anchor side") {
			t.Errorf("%s: error = %v, want an unknown anchor side", name, err)
		}
	}
}

// TestFromProtoNodeEmptyListsAreUnset checks every empty repeated field of a
// node arrives as a nil list.
func TestFromProtoNodeEmptyListsAreUnset(t *testing.T) {
	n, err := fromProtoNode(&heraclesv1.Node{
		Name: "box", Type: "linux", Runtime: heraclesv1.Runtime_RUNTIME_IMAGE,
		Cmd: []string{}, Env: []string{}, Binds: []string{}, PublishedPorts: []string{},
		SeedFiles: []*heraclesv1.SeedFile{}, Protocols: []*heraclesv1.ProtocolBinding{},
		Interfaces: []*heraclesv1.Interface{}, ModelProviders: []*heraclesv1.ModelProvider{},
	})
	if err != nil {
		t.Fatalf("fromProtoNode: %v", err)
	}
	if n.Cmd != nil || n.Env != nil || n.Binds != nil || n.PublishedPorts != nil ||
		n.SeedFiles != nil || n.Protocols != nil || n.Interfaces != nil || n.ModelProviders != nil {
		t.Fatalf("empty repeated fields must be nil, got %+v", n)
	}
}
