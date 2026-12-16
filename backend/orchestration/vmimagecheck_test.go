package orchestration

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
	"heracles/backend/orchestration/management"
)

// qcow2Image returns the header of a self-contained qcow2 version 3 disk.
func qcow2Image() []byte {
	b := make([]byte, 104)
	binary.BigEndian.PutUint32(b, 0x514649fb)
	binary.BigEndian.PutUint32(b[4:], 3)
	binary.BigEndian.PutUint64(b[24:], 1<<30)
	return b
}

// linuxImage returns the first kilobyte of a Linux kernel image.
func linuxImage() []byte {
	b := make([]byte, 0x400)
	copy(b[0x202:], "HdrS")
	binary.LittleEndian.PutUint16(b[0x206:], 0x020f)
	return b
}

// writeVMFile writes an image file, creating its directory.
func writeVMFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// vmScenarioYAML is a scenario of vm nodes only, one per way of naming an
// image: a disk, a kernel, a USB image, and files of the scenario itself.
const vmScenarioYAML = `
id: demo
nodes:
  - name: good
    runtime: vm
    vm: {disk: disk.qcow2, cpu: 1, memory_mib: 512, firmware: bios, usb_image: stick.img}
  - name: kernel
    runtime: vm
    vm: {disk: bzImage, boot: kernel, cpu: 1, memory_mib: 512, firmware: bios}
  - name: own
    runtime: vm
    vm: {disk: files/own.qcow2, cpu: 1, memory_mib: 512, firmware: bios}
  - name: usbdisk
    runtime: vm
    vm: {disk: disk.qcow2, cpu: 1, memory_mib: 512, firmware: bios, usb_image: disk.qcow2}
  - name: rawdisk
    runtime: vm
    vm: {disk: stick.img, cpu: 1, memory_mib: 512, firmware: bios}
  - name: diskkernel
    runtime: vm
    vm: {disk: disk.qcow2, boot: kernel, cpu: 1, memory_mib: 512, firmware: bios}
  - name: gone
    runtime: vm
    vm: {disk: gone.qcow2, cpu: 1, memory_mib: 512, firmware: bios, usb_image: files/gone.img}
  - name: folder
    runtime: vm
    vm: {disk: folder, cpu: 1, memory_mib: 512, firmware: bios}
`

// newVMCheckOrch builds an orchestrator over the scenario demo of
// vmScenarioYAML with the image files its sound nodes name: a qcow2 disk, a
// raw stick, a Linux kernel and a qcow2 under the scenario's files, plus a
// directory where one node expects an image.
func newVMCheckOrch(t *testing.T) (*Orchestrator, *management.Library, string) {
	t.Helper()
	root := t.TempDir()
	writeScenario(t, root, "demo", vmScenarioYAML)
	o, lib := newOrchAndLibrary(t, root, &imageDeployer{recordingDeployer: &recordingDeployer{}})
	o.cfg.Deployment.QEMUImage = "registry.example/qemu-runner:1"
	vmDir := t.TempDir()
	o.cfg.Paths.VMDir = vmDir
	writeVMFile(t, filepath.Join(vmDir, "disk.qcow2"), qcow2Image())
	writeVMFile(t, filepath.Join(vmDir, "stick.img"), make([]byte, 512))
	writeVMFile(t, filepath.Join(vmDir, "bzImage"), linuxImage())
	writeVMFile(t, filepath.Join(root, "demo", "src", "files", "own.qcow2"), qcow2Image())
	if err := os.Mkdir(filepath.Join(vmDir, "folder"), 0o750); err != nil {
		t.Fatal(err)
	}
	return o, lib, root
}

// TestCheckScenarioVMImages checks each vm node's disk, kernel and USB
// image is judged by what the file is: a sound one passes, wherever it
// lives; a missing one, one that is not a file and one of a format the node
// cannot use that way are each a problem on the node's field, in node
// order.
func TestCheckScenarioVMImages(t *testing.T) {
	o, _, _ := newVMCheckOrch(t)
	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	type row struct{ code, node, field, message, remedy string }
	want := []row{
		{scenario.CodeVMUSBImageUnusable, "usbdisk", "vm.usb_image", `Node "usbdisk": USB image "disk.qcow2" (qcow2 v3) cannot be a USB stick`, "-O raw"},
		{scenario.CodeVMDiskUnusable, "rawdisk", "vm.disk", `Node "rawdisk": disk "stick.img" (Raw) cannot be booted as a disk.`, "-O qcow2"},
		{scenario.CodeVMKernelUnusable, "diskkernel", "vm.disk", `Node "diskkernel": kernel "disk.qcow2" (qcow2 v3) is not a kernel QEMU can load.`, "boot to disk"},
		{scenario.CodeVMImageMissing, "gone", "vm.disk", `Node "gone": disk "gone.qcow2" does not exist.`, "VM images"},
		{scenario.CodeVMImageMissing, "gone", "vm.usb_image", `Node "gone": USB image "files/gone.img" does not exist.`, "scenario's files"},
		{scenario.CodeVMImageUnreadable, "folder", "vm.disk", `Node "folder": disk "folder" cannot be read.`, "not a regular file"},
	}
	if len(problems) != len(want) {
		t.Fatalf("problems = %+v, want %d of them", problems, len(want))
	}
	for i, w := range want {
		p := problems[i]
		if p.Code != w.code || p.Target != (ProblemTarget{Kind: ProblemTargetNode, Name: w.node, Field: w.field}) || p.Section != scenario.SectionGeneral {
			t.Errorf("problem %d = %+v, want %s on %s %s in general", i, p, w.code, w.node, w.field)
		}
		if !strings.HasPrefix(p.Message, w.message) || !strings.Contains(p.Remedy, w.remedy) {
			t.Errorf("problem %d texts = %q / %q, want %q / one holding %q", i, p.Message, p.Remedy, w.message, w.remedy)
		}
	}
}

// TestCheckScenarioVMImageUnreadable checks a file the server may not read
// and a link out of the library are each their own problem, not a failed
// check.
func TestCheckScenarioVMImageUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	o, _, root := newVMCheckOrch(t)
	writeScenario(t, root, "demo", `
id: demo
nodes:
  - name: locked
    runtime: vm
    vm: {disk: locked.qcow2, cpu: 1, memory_mib: 512, firmware: bios, usb_image: away.img}
`)
	vmDir := o.cfg.Paths.VMDir
	writeVMFile(t, filepath.Join(vmDir, "locked.qcow2"), qcow2Image())
	if err := os.Chmod(filepath.Join(vmDir, "locked.qcow2"), 0); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "stick.img")
	writeVMFile(t, outside, make([]byte, 512))
	if err := os.Symlink(outside, filepath.Join(vmDir, "away.img")); err != nil {
		t.Fatal(err)
	}
	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil || len(problems) != 2 {
		t.Fatalf("CheckScenario = %+v, %v, want two problems", problems, err)
	}
	for i, remedy := range []string{"read permission", "out of the library folder"} {
		if problems[i].Code != scenario.CodeVMImageUnreadable || !strings.Contains(problems[i].Remedy, remedy) {
			t.Errorf("problem %d = %+v, want vm_image_unreadable saying %q", i, problems[i], remedy)
		}
	}
}

// failingVMImages is a NodeVMImages whose every answer is err.
type failingVMImages struct{ err error }

func (f failingVMImages) NodeVMImage(context.Context, string, string) (management.VMImage, error) {
	return management.VMImage{}, f.err
}

// TestCheckScenarioVMImageError checks a failure other than a missing or
// unreadable file fails the check, and that an orchestrator without a
// reader skips the rule.
func TestCheckScenarioVMImageError(t *testing.T) {
	o, _, _ := newVMCheckOrch(t)
	boom := errors.New("library unavailable")
	o.UseVMImages(failingVMImages{boom})
	if _, err := o.CheckScenario(context.Background(), "demo"); !errors.Is(err, boom) || errors.Is(err, ErrScenarioNotFound) {
		t.Fatalf("CheckScenario = %v, want the reader's error", err)
	}
	o.UseVMImages(nil)
	if problems, err := o.CheckScenario(context.Background(), "demo"); err != nil || len(problems) != 0 {
		t.Fatalf("CheckScenario without a reader = %+v, %v, want no problem", problems, err)
	}
}

// TestDeployRefusesUnusableVMImages checks a deploy is refused with the
// problems CheckScenario lists for the vm nodes' image files, before any
// container exists.
func TestDeployRefusesUnusableVMImages(t *testing.T) {
	o, lib, _ := newVMCheckOrch(t)
	checked, err := o.CheckScenario(context.Background(), "demo")
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	_, err = o.Deploy(context.Background(), "demo", revision(t, lib), false)
	if !errors.Is(err, ErrNotDeployable) {
		t.Fatalf("Deploy = %v, want ErrNotDeployable", err)
	}
	for _, p := range checked {
		if !strings.Contains(err.Error(), p.Message) {
			t.Errorf("Deploy's error %q lacks the problem %q", err, p.Message)
		}
	}
	if o.registry.IsRunning("demo") {
		t.Fatal("a refused deploy left the scenario registered")
	}
}

// TestVMImageProblemsOrder checks the rule's problems sit after the
// descriptor's and before the framework images'.
func TestVMImageProblemsOrder(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", checkScenarioYAML)
	writeControllerScript(t, root, declaredScript)
	dep := &imageDeployer{recordingDeployer: &recordingDeployer{}, missing: map[string]bool{"heracles/node-runner:test": true}}
	o := newCheckOrch(t, root, dep)
	if err := os.Remove(filepath.Join(o.cfg.Paths.VMDir, "vyos.qcow2")); err != nil {
		t.Fatal(err)
	}
	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	var codes []string
	for _, p := range problems {
		codes = append(codes, p.Code)
	}
	if want := []string{scenario.CodeBusTooFewMembers, scenario.CodeVMImageMissing, scenario.CodeImageMissing}; !reflect.DeepEqual(codes, want) {
		t.Fatalf("codes = %v, want %v", codes, want)
	}
}

// TestCheckScenarioVMInitrd checks a kernel boot's initrd is a problem on
// vm.initrd only when it does not exist or cannot be read: any file is an
// initrd, a compressed archive and one under the scenario's files included.
func TestCheckScenarioVMInitrd(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
id: demo
nodes:
  - name: packed
    runtime: vm
    vm: {disk: bzImage, boot: kernel, initrd: initramfs.cpio.gz, cpu: 1, memory_mib: 512, firmware: bios}
  - name: own
    runtime: vm
    vm: {disk: bzImage, boot: kernel, initrd: files/boot/initrd.img, cpu: 1, memory_mib: 512, firmware: bios}
  - name: gone
    runtime: vm
    vm: {disk: bzImage, boot: kernel, initrd: files/gone.img, cpu: 1, memory_mib: 512, firmware: bios}
  - name: folder
    runtime: vm
    vm: {disk: bzImage, boot: kernel, initrd: folder, cpu: 1, memory_mib: 512, firmware: bios}
`)
	o, _ := newOrchAndLibrary(t, root, &imageDeployer{recordingDeployer: &recordingDeployer{}})
	o.cfg.Deployment.QEMUImage = "registry.example/qemu-runner:1"
	vmDir := t.TempDir()
	o.cfg.Paths.VMDir = vmDir
	writeVMFile(t, filepath.Join(vmDir, "bzImage"), linuxImage())
	// A gzip stream, which the listing takes for a compressed image
	writeVMFile(t, filepath.Join(vmDir, "initramfs.cpio.gz"), append([]byte{0x1f, 0x8b, 0x08}, make([]byte, 64)...))
	writeVMFile(t, filepath.Join(root, "demo", "src", "files", "boot", "initrd.img"), []byte("070701"))
	if err := os.Mkdir(filepath.Join(vmDir, "folder"), 0o750); err != nil {
		t.Fatal(err)
	}

	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	type row struct{ code, node, message string }
	want := []row{
		{scenario.CodeVMImageMissing, "gone", `Node "gone": initrd "files/gone.img" does not exist.`},
		{scenario.CodeVMImageUnreadable, "folder", `Node "folder": initrd "folder" cannot be read.`},
	}
	if len(problems) != len(want) {
		t.Fatalf("problems = %+v, want %d of them", problems, len(want))
	}
	for i, w := range want {
		p := problems[i]
		if p.Code != w.code || p.Target != (ProblemTarget{Kind: ProblemTargetNode, Name: w.node, Field: "vm.initrd"}) || p.Message != w.message || p.Remedy == "" {
			t.Errorf("problem %d = %+v, want %s on %s vm.initrd saying %q with a remedy", i, p, w.code, w.node, w.message)
		}
	}
}
