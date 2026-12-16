package orchestration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"heracles/backend/domain/scenario"
)

// imageDeployer is a recordingDeployer whose images are present unless
// named in missing; err makes every ImageExists fail. checked records the
// references asked about.
type imageDeployer struct {
	*recordingDeployer
	missing map[string]bool
	err     error
	checked []string
}

func (d *imageDeployer) ImageExists(_ context.Context, ref string) (bool, error) {
	d.checked = append(d.checked, ref)
	if d.err != nil {
		return false, d.err
	}
	return !d.missing[ref], nil
}

// newCheckOrch builds an orchestrator over root on dep, with the qemu image
// pulled from a registry rather than built.
func newCheckOrch(t *testing.T, root string, dep *imageDeployer) *Orchestrator {
	t.Helper()
	o, _ := newOrchAndLibrary(t, root, dep)
	o.cfg.Deployment.QEMUImage = "registry.example/qemu-runner:1"
	// The vm node of checkScenarioYAML boots a disk the library holds
	o.cfg.Paths.VMDir = t.TempDir()
	writeVMFile(t, filepath.Join(o.cfg.Paths.VMDir, "vyos.qcow2"), qcow2Image())
	return o
}

// writeControllerScript writes scenario "demo"'s controller script c.py with
// the given body.
func writeControllerScript(t *testing.T, root, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "demo", "src", "c.py"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// declaredScript is a controller script that declares its signals.
const declaredScript = "INPUTS = ()\nOUTPUTS = ()\n"

// checkScenarioYAML breaks one descriptor rule (a one-member bus) and needs
// the runner (a controller) and the qemu image (a vm node).
const checkScenarioYAML = `
id: demo
nodes:
  - name: plc
    runtime: controller
    controller: {script: c.py, step: 10ms}
  - name: guest
    runtime: vm
    vm: {disk: vyos.qcow2, kind: vyos, cpu: 1, memory_mib: 1024, firmware: bios}
buses:
  - {name: canbus-01, kind: can, members: [plc]}
`

// TestCheckScenarioDescriptorAndImageProblems checks the descriptor's
// problems come first, then one image problem per built framework image the
// host lacks, and that a pulled framework image is never checked.
func TestCheckScenarioDescriptorAndImageProblems(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", checkScenarioYAML)
	writeControllerScript(t, root, declaredScript)
	dep := &imageDeployer{recordingDeployer: &recordingDeployer{}, missing: map[string]bool{"heracles/node-runner:test": true}}
	o := newCheckOrch(t, root, dep)

	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	var codes []string
	for _, p := range problems {
		codes = append(codes, p.Code)
	}
	if want := []string{scenario.CodeBusTooFewMembers, scenario.CodeImageMissing}; !reflect.DeepEqual(codes, want) {
		t.Fatalf("codes = %v, want %v", codes, want)
	}
	if got := problems[1].Target; got.Kind != ProblemTargetImage || got.Name != "heracles/node-runner:test" {
		t.Fatalf("image problem target = %+v, want the runner image", got)
	}
	if want := []string{"heracles/node-runner:test"}; !reflect.DeepEqual(dep.checked, want) {
		t.Fatalf("checked images = %v, want only the built runner", dep.checked)
	}
}

// TestCheckScenarioReady checks a scenario with no problem and every image
// present gets an empty list.
func TestCheckScenarioReady(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "id: demo\nnodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}}\n")
	writeControllerScript(t, root, declaredScript)
	o := newCheckOrch(t, root, &imageDeployer{recordingDeployer: &recordingDeployer{}})
	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil || len(problems) != 0 {
		t.Fatalf("CheckScenario = %+v, %v, want no problem", problems, err)
	}
}

// TestCheckScenarioErrors checks an unknown scenario is ErrScenarioNotFound
// and an image that cannot be inspected fails the check.
func TestCheckScenarioErrors(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", checkScenarioYAML)
	writeControllerScript(t, root, declaredScript)
	boom := errors.New("daemon unreachable")
	o := newCheckOrch(t, root, &imageDeployer{recordingDeployer: &recordingDeployer{}, err: boom})

	if _, err := o.CheckScenario(context.Background(), "ghost"); !errors.Is(err, ErrScenarioNotFound) {
		t.Fatalf("CheckScenario(ghost) = %v, want ErrScenarioNotFound", err)
	}
	if _, err := o.CheckScenario(context.Background(), "demo"); !errors.Is(err, boom) {
		t.Fatalf("CheckScenario = %v, want the image check's error", err)
	}
}

// TestCheckScenarioReadsTheNodesCode checks a script without its signal
// constants is a problem placed before the descriptor's, a program that
// cannot be read fails the check without passing for a missing scenario.
func TestCheckScenarioReadsTheNodesCode(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", checkScenarioYAML)
	writeControllerScript(t, root, "def scan(io, dt):\n    pass\n")
	o := newCheckOrch(t, root, &imageDeployer{recordingDeployer: &recordingDeployer{}})
	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	if len(problems) == 0 || problems[0].Code != scenario.CodeScriptSignalsMissing || problems[0].Target.Name != "plc" {
		t.Fatalf("problems = %+v, want script_signals_missing on plc first", problems)
	}

	writeScenario(t, root, "plc", "id: plc\nnodes:\n  - {name: p, runtime: openplc, openplc: {program: files/p.zip}}\n")
	if _, err := o.CheckScenario(context.Background(), "plc"); err == nil || errors.Is(err, ErrScenarioNotFound) {
		t.Fatalf("CheckScenario(missing program) = %v, want an error other than ErrScenarioNotFound", err)
	}
}
