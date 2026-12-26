package schema

import (
	"testing"
	"time"
)

// TestImageSourceDisplay checks each source renders its status label.
func TestImageSourceDisplay(t *testing.T) {
	cases := map[string]struct {
		src  *ImageSource
		want string
	}{
		"nil source is empty":   {nil, ""},
		"empty source is empty": {&ImageSource{}, ""},
		"reference":             {&ImageSource{Ref: "debian:12"}, "debian:12"},
		"build":                 {&ImageSource{Build: &ImageBuild{Dockerfile: "FROM scratch"}}, "build"},
		"packages":              {&ImageSource{Packages: &ImagePackages{Base: "debian:12"}}, "packages"},
		"reference wins":        {&ImageSource{Ref: "r", Build: &ImageBuild{}}, "r"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.src.Display(); got != tc.want {
				t.Errorf("Display() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestLinkKind checks a link is wifi when it joins two radios, ethernet
// otherwise.
func TestLinkKind(t *testing.T) {
	cases := map[string]struct {
		link Link
		want LinkKind
	}{
		"radio link is wifi":     {Link{A: Endpoint{Node: "a", Iface: "wlan0"}, Wireless: true}, LinkKindWifi},
		"wired link is ethernet": {Link{A: Endpoint{Node: "a", Iface: "eth1"}}, LinkKindEthernet},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.link.Kind(); got != tc.want {
				t.Errorf("Kind() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestLinkConditioned checks a link counts as conditioned when either
// direction imposes anything, and IsZero sees every field.
func TestLinkConditioned(t *testing.T) {
	cases := map[string]struct {
		link Link
		want bool
	}{
		"clean":        {Link{}, false},
		"delay a to b": {Link{AToB: Conditioning{Delay: time.Millisecond}}, true},
		"rate b to a":  {Link{BToA: Conditioning{RateBitsPerSec: 8}}, true},
		"jitter only":  {Link{AToB: Conditioning{Jitter: time.Millisecond}}, true},
		"loss only":    {Link{BToA: Conditioning{LossPercent: 1}}, true},
		"corrupt only": {Link{AToB: Conditioning{CorruptPercent: 1}}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.link.Conditioned(); got != tc.want {
				t.Fatalf("Conditioned() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestNetworkDeviceRunsFRR checks a device runs FRR only for static or dynamic
// routes.
func TestNetworkDeviceRunsFRR(t *testing.T) {
	cases := map[string]struct {
		c    NetworkDeviceConfig
		want bool
	}{
		"plain router":    {NetworkDeviceConfig{Mode: NetworkModeRouter, NAT: "eth0"}, false},
		"static routes":   {NetworkDeviceConfig{Mode: NetworkModeRouter, Routes: []RouteRule{{Destination: "10.0.0.0/8"}}}, true},
		"dynamic routing": {NetworkDeviceConfig{Mode: NetworkModeRouter, Routing: &RoutingConfig{}}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.c.RunsFRR(); got != tc.want {
				t.Errorf("RunsFRR() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestNodeRunsNodeRunner checks plants and controllers always run the
// node-runner, an openplc node only with an io map, and no other runtime.
func TestNodeRunsNodeRunner(t *testing.T) {
	cases := map[string]struct {
		node Node
		want bool
	}{
		"plant":                {Node{Runtime: RuntimePlant}, true},
		"controller":           {Node{Runtime: RuntimeController}, true},
		"openplc with io map":  {Node{Runtime: RuntimeOpenPLC, OpenPLC: &OpenPLCSource{IO: map[string]string{"level": "%ID0"}}}, true},
		"openplc without io":   {Node{Runtime: RuntimeOpenPLC, OpenPLC: &OpenPLCSource{Program: "files/p.zip"}}, false},
		"openplc without spec": {Node{Runtime: RuntimeOpenPLC}, false},
		"image":                {Node{Runtime: RuntimeImage}, false},
		"vm":                   {Node{Runtime: RuntimeVM}, false},
		"hardware":             {Node{Runtime: RuntimeHardware}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.node.RunsNodeRunner(); got != tc.want {
				t.Errorf("RunsNodeRunner() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestVMSourceWithDefaults checks every empty launch trait gets its default
// and a set one is kept.
func TestVMSourceWithDefaults(t *testing.T) {
	got := VMSource{Disk: "d.qcow2"}.WithDefaults()
	want := VMSource{Disk: "d.qcow2", Boot: VMBootDisk, Firmware: FirmwareBIOS, DiskBus: VMDiskBusVirtio, Display: VMDisplaySerial, Accel: VMAccelKVM, Arch: VMArchAMD64}
	if got != want {
		t.Errorf("WithDefaults() = %+v, want %+v", got, want)
	}
	set := VMSource{Boot: VMBootKernel, Firmware: FirmwareUEFI, DiskBus: VMDiskBusSATA, Display: VMDisplayGraphical, Accel: VMAccelEmulated, Arch: VMArchI386}
	if got := set.WithDefaults(); got != set {
		t.Errorf("WithDefaults() = %+v, want it unchanged", got)
	}
}

// TestVMSourceEffectiveCPUModel checks an explicit model wins and the
// default follows the acceleration, then the architecture.
func TestVMSourceEffectiveCPUModel(t *testing.T) {
	cases := map[string]struct {
		vm   VMSource
		want string
	}{
		"zero value runs on kvm":     {VMSource{}, "host"},
		"kvm i386 is still host":     {VMSource{Accel: VMAccelKVM, Arch: VMArchI386}, "host"},
		"emulated i386":              {VMSource{Accel: VMAccelEmulated, Arch: VMArchI386}, "qemu32,+nx,+pae"},
		"emulated x86_64":            {VMSource{Accel: VMAccelEmulated, Arch: VMArchAMD64}, "qemu64"},
		"emulated default arch":      {VMSource{Accel: VMAccelEmulated}, "qemu64"},
		"explicit model always wins": {VMSource{Accel: VMAccelEmulated, CPUModel: "max"}, "max"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.vm.EffectiveCPUModel(); got != tc.want {
				t.Errorf("EffectiveCPUModel() = %q, want %q", got, tc.want)
			}
		})
	}
}
