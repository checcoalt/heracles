package deployment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestEveryRuntimeHasAProfile fails the moment a runtime is added to schema
// without a matching deployment profile -- the check that would have caught
// RuntimeHardware missing from BuildImages' framework-skip list before it
// shipped.
//
// It walks schema.NodeRuntimes() rather than a list written out here. The
// hand-written version did not do its job twice over: it silently omitted hmi
// and agent, freezing two runtimes that parsed fine and then failed at deploy
// with "unknown runtime", and it did not notice bus arriving at all, because
// a list nobody updates cannot trip. Deriving it means a new constant is
// caught by whichever of the two ends is left unwired.
func TestEveryRuntimeHasAProfile(t *testing.T) {
	for _, r := range schema.NodeRuntimes() {
		if _, ok := runtimeProfiles[schema.Runtime(r)]; !ok {
			t.Errorf("runtime %q has no entry in runtimeProfiles", r)
		}
	}
	if len(runtimeProfiles) != len(schema.NodeRuntimes()) {
		t.Errorf("runtimeProfiles has %d entries, want %d -- one per schema.NodeRuntimes() entry, no more",
			len(runtimeProfiles), len(schema.NodeRuntimes()))
	}
}

// TestStageVMBinds checks stageVM mounts the compiled spec and the disk
// read-only, and nothing writable: packet capture is the observer's,
// host-side.
func TestStageVMBinds(t *testing.T) {
	m := &Manager{}
	node, nodes, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	layout := Layout{
		SpecDir: t.TempDir(),
		VMDir:   t.TempDir(),
	}

	st, err := stageVM(t.Context(), m, node, nodes, links, nil, layout)
	if err != nil {
		t.Fatalf("stageVM: %v", err)
	}

	if len(st.Binds) != 2 || !strings.HasSuffix(st.Binds[0], ":"+specMount+":ro") || !strings.HasSuffix(st.Binds[1], ":ro") {
		t.Fatalf("binds = %v, want the spec and the read-only disk only", st.Binds)
	}
	for _, b := range st.Binds {
		if strings.Contains(b, vmUSBDir) {
			t.Fatalf("binds = %v: no usb_image was declared, stageVM must not add a usb bind", st.Binds)
		}
	}
}

// TestStageVMUSBImageBind checks stageVM adds a read-only bind for an
// optional usb_image, resolved from the vm/ library the same way as the disk:
// QEMU opens it with snapshot=on, so the guest's writes never reach the file.
func TestStageVMUSBImageBind(t *testing.T) {
	m := &Manager{}
	node, nodes, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	node.VM.USBImage = "payload.img"
	nodes[0] = node
	layout := Layout{
		SpecDir: t.TempDir(),
		VMDir:   t.TempDir(),
	}

	st, err := stageVM(t.Context(), m, node, nodes, links, nil, layout)
	if err != nil {
		t.Fatalf("stageVM: %v", err)
	}

	wantUSBBind := filepath.Join(layout.VMDir, "payload.img") + ":" + vmUSBDir + "/payload.img:ro"
	var gotUSBBind bool
	for _, b := range st.Binds {
		if b == wantUSBBind {
			gotUSBBind = true
		}
	}
	if !gotUSBBind {
		t.Fatalf("binds = %v, want a usb image bind %q", st.Binds, wantUSBBind)
	}
}

// TestStageVMInitrdBind checks stageVM mounts a kernel boot's initrd
// read-only under its own directory, from the vm library or, for a files/
// name, from the scenario's sources, as it resolves the kernel; and refuses
// one a symlink leads out of its root.
func TestStageVMInitrdBind(t *testing.T) {
	m := &Manager{}
	layout := Layout{SpecDir: t.TempDir(), VMDir: t.TempDir(), SrcDir: t.TempDir()}
	cases := []struct{ name, initrd, host string }{
		{"library", "initramfs.cpio.gz", filepath.Join(layout.VMDir, "initramfs.cpio.gz")},
		{"scenario files", "files/boot/initramfs.cpio.gz", filepath.Join(layout.SrcDir, "files/boot/initramfs.cpio.gz")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node, nodes, links := vmTopology("rtos", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
			node.VM.Boot, node.VM.Initrd = schema.VMBootKernel, tc.initrd
			nodes[0] = node
			st, err := stageVM(t.Context(), m, node, nodes, links, nil, layout)
			if err != nil {
				t.Fatalf("stageVM: %v", err)
			}
			want := tc.host + ":" + vmInitrdDir + "/initramfs.cpio.gz:ro"
			if len(st.Binds) != 3 || st.Binds[2] != want {
				t.Fatalf("binds = %v, want the spec, the kernel and the initrd bind %q", st.Binds, want)
			}
		})
	}

	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(layout.VMDir, "escape.img")); err != nil {
		t.Fatal(err)
	}
	node, nodes, links := vmTopology("rtos", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	node.VM.Boot, node.VM.Initrd = schema.VMBootKernel, "escape.img"
	nodes[0] = node
	if _, err := stageVM(t.Context(), m, node, nodes, links, nil, layout); err == nil {
		t.Fatal("stageVM with an initrd symlinked out of the vm library = nil, want a refusal")
	}
}

// TestImageForUnconfiguredFramework checks a runtime whose fixed framework
// image was left unset in ManagerConfig fails loudly, naming the node and the
// runtime, rather than starting a container with an empty image reference.
func TestImageForUnconfiguredFramework(t *testing.T) {
	m := NewManager(&fakeDeployer{}, testScenarioID, ManagerConfig{})
	node := schema.Node{Name: "field1", Runtime: schema.RuntimeHardware, Hardware: &schema.HardwareSpec{}}
	_, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err == nil {
		t.Fatal("expected an error when no framework image is configured for the runtime")
	}
}

// TestGooseIcdModelBinds checks each goose_icd publisher's model config is
// mounted read-only at its binding's index, and nothing else is.
func TestGooseIcdModelBinds(t *testing.T) {
	srcDir := t.TempDir()
	icd := func(role string, config map[string]string) schema.ProtocolBinding {
		return schema.ProtocolBinding{Protocol: "goose_icd", Role: role, Config: config}
	}
	node := schema.Node{Protocols: []schema.ProtocolBinding{
		{Protocol: "goose", Role: "publisher", Config: map[string]string{"iface": "eth1"}},
		icd("subscriber", map[string]string{"host": "ied"}),
		icd("publisher", map[string]string{"model_config": "files/a.cfg"}),
		icd("publisher", map[string]string{}),
		icd("publisher", map[string]string{"model_config": "files/b.cfg"}),
	}}
	got, err := gooseIcdModelBinds(node, srcDir)
	if err != nil {
		t.Fatalf("gooseIcdModelBinds: %v", err)
	}
	want := []string{
		filepath.Join(srcDir, "files", "a.cfg") + ":" + gooseIcdModelMount(2) + ":ro",
		filepath.Join(srcDir, "files", "b.cfg") + ":" + gooseIcdModelMount(4) + ":ro",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("binds = %v, want %v", got, want)
	}

	none, err := gooseIcdModelBinds(schema.Node{}, srcDir)
	if err != nil || len(none) != 0 {
		t.Fatalf("binds of a node without goose_icd = %v, %v, want none", none, err)
	}

	escaping := schema.Node{Protocols: []schema.ProtocolBinding{icd("publisher", map[string]string{"model_config": "../x.cfg"})}}
	if _, err := gooseIcdModelBinds(escaping, srcDir); err == nil || !strings.Contains(err.Error(), "goose_icd model config") {
		t.Fatalf("escaping model config: err = %v, want it named", err)
	}
}
