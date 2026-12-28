package orchestration

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"heracles/backend/domain/medium"
	"heracles/backend/domain/scenario"
	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/session"
)

// compileDeployer is a recordingDeployer whose one-shot compile containers end
// with exit status code, after onWait when set.
type compileDeployer struct {
	*recordingDeployer
	code   int
	onWait func()
}

// Wait ends at once with the scripted status.
func (d *compileDeployer) Wait(context.Context, string) (int, error) {
	if d.onWait != nil {
		d.onWait()
	}
	return d.code, nil
}

// writeSource writes one file of scenario "demo"'s src/.
func writeSource(t *testing.T, root, rel, content string) {
	t.Helper()
	writeVMFile(t, filepath.Join(root, "demo", "src", filepath.FromSlash(rel)), []byte(content))
}

// openPLCProject is an OpenPLC Editor project archive.
func openPLCProject(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	if _, err := w.Create("project.json"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// declaredScript is a controller script that declares its signals.
const declaredScript = "INPUTS = ()\nOUTPUTS = ()\n"

// problemsOf returns "code target" of each problem CheckScenario lists for
// scenario "demo", in order.
func problemsOf(t *testing.T, o *Orchestrator) []string {
	t.Helper()
	problems, err := o.CheckScenario(t.Context(), "demo")
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	var out []string
	for _, p := range problems {
		out = append(out, p.Code+" "+p.Target.Name)
		if p.Message == "" || p.Remedy == "" || p.Section == "" {
			t.Errorf("problem %+v lacks its texts or section", p)
		}
	}
	return out
}

// brokenYAML breaks one rule of each kind, in the order they are listed.
const brokenYAML = `
nodes:
  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, interfaces: [{name: can0, can: true}]}
  - {name: guest, runtime: vm, vm: {disk: gone.qcow2, cpu: 1, memory_mib: 1024, firmware: bios}}
  - {name: web, image: img, binds: ["/srv/data:/data", "files/gone:/g"], published_ports: ["8086:8086"]}
  - {name: agent, image: img, actor: true, model_providers: [{name: local, base_url: "http://localhost:11434/v1", model: m}]}
  - {name: uplink, runtime: hardware, hardware: {port: nosuch, mode: macvlan}}
  - {name: gateway, runtime: hardware, hardware: {port: lab, mode: macvlan}}
  - {name: ap, image: img, interfaces: [{name: wlan0, radio: {role: ap, ssid: s, frequency_mhz: 2412}}]}
buses:
  - {name: canbus-01, members: [{node: plc, iface: can0}]}
`

// TestCheckScenarioListsWhatADeployRefuses checks one list holds the problems of
// the nodes' code, the descriptor, the nodes' files, the host's configuration, the
// hardware and radios another scenario holds and its published ports, and that a
// deploy is refused with the same list, leaving nothing claimed.
func TestCheckScenarioListsWhatADeployRefuses(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", brokenYAML)
	writeSource(t, root, "c.py", "def scan(io, dt):\n    pass\n")
	dep := &recordingDeployer{}
	o, _ := newOrchAndLibrary(t, root, dep)
	o.cfg.Paths.VMDir = t.TempDir()
	o.cfg.Hardware.Ports = map[string]string{"lab": "enp3s0"}
	o.portProbe = &fakePortProbe{taken: map[string]bool{"127.0.0.1:8086/tcp": true}}
	o.claims.Take("other", []medium.Claim{
		{Resource: "port enp3s0", Exclusive: true}, {Resource: "the simulated wifi radios", Exclusive: true},
	})
	want := []string{
		"script_signals_missing plc",
		"bus_too_few_members canbus-01",
		"vm_image_missing guest",
		"node_file_unusable web",
		"vm_network_unusable guest",
		"bind_refused web",
		"actor_without_model_proxy agent",
		"hardware_missing uplink",
		"hardware_taken gateway",
		"hardware_taken ap",
		"host_port_taken web",
	}
	o.cfg.Deployment.PublishedPortAddress = netip.MustParseAddr("127.0.0.1")
	if got := problemsOf(t, o); !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}

	problems, err := o.CheckScenario(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	err = failedDeploy(t, o)
	if !errors.Is(err, ErrNotDeployable) {
		t.Fatalf("Deploy = %v, want ErrNotDeployable", err)
	}
	for _, p := range problems {
		if !strings.Contains(err.Error(), p.Error()) {
			t.Errorf("Deploy's error %q lacks the problem %q", err, p.Error())
		}
	}
	if len(dep.built)+len(dep.deployed) != 0 {
		t.Error("a refused deploy built or started something")
	}
	o.claims.Release("other")
	if left := o.claims.Conflicts("third", []medium.Claim{{Resource: "port enp3s0", Exclusive: true}}); left != nil {
		t.Errorf("a refused deploy left the port claimed: %+v", left)
	}
}

// TestWarningsDoNotBlockADeploy checks a lone plant, whose actuator nobody writes, is
// warned about, after the problems that block, and deploys once those are fixed, with
// the warning in its events and deploy log, its actuator read at 0.
func TestWarningsDoNotBlockADeploy(t *testing.T) {
	const plant = "nodes:\n  - {name: tank, runtime: plant, plant: {script: t.py, step: 10ms}}\n"
	root := t.TempDir()
	writeScenario(t, root, "demo", plant+"buses:\n  - {name: can0}\n")
	writeSource(t, root, "t.py", "SENSORS = ('level',)\nACTUATORS = ('inflow',)\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	if got, want := problemsOf(t, o), []string{"bus_too_few_members can0", "signal_unwritten tank"}; !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}
	if err := failedDeploy(t, o); !errors.Is(err, ErrNotDeployable) || !strings.Contains(err.Error(), "can0") || strings.Contains(err.Error(), "inflow") {
		t.Fatalf("Deploy = %v, want a refusal for the bus alone", err)
	}

	writeScenario(t, root, "demo", plant)
	if got, want := problemsOf(t, o), []string{"signal_unwritten tank"}; !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}
	if _, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy = %v, want warnings not to block it", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)
	if got, err := o.ReadSignals(t.Context(), "demo", []string{"inflow"}); err != nil || got["inflow"] != (session.Signal{}) {
		t.Errorf("ReadSignals(inflow) = %+v, %v; want 0, never written", got, err)
	}
	logged, err := o.DownloadDeployLog(t.Context(), "demo")
	if err != nil || !slices.ContainsFunc(logged, func(e events.Event) bool {
		return e.Level == slog.LevelWarn && strings.Contains(e.Message, `"inflow"`)
	}) {
		t.Errorf("deploy log = %+v, %v; want a WARN naming inflow", logged, err)
	}
}

// TestCheckScenarioReady checks a scenario with nothing to fix gets an empty
// list, without asking Docker anything: images a deploy builds or pulls itself
// are no problem, nor are protocol settings left to their defaults.
func TestCheckScenarioReady(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes:\n  - {name: plc, runtime: controller, controller: {script: c.py, step: 10ms}, protocols: [{protocol: ethernet_ip, role: server}]}\n")
	writeSource(t, root, "c.py", declaredScript)
	o, _ := newOrchAndLibrary(t, root, &recordingDeployer{down: errors.New("daemon unreachable")})
	if got := problemsOf(t, o); got != nil {
		t.Fatalf("problems = %q, want none", got)
	}
	if _, err := o.CheckScenario(t.Context(), "ghost"); !errors.Is(err, ErrScenarioNotFound) {
		t.Fatalf("CheckScenario(ghost) = %v, want ErrScenarioNotFound", err)
	}
}

// TestCheckScenarioUnreadPlant checks a plant whose script is missing has that
// problem alone: the field bus rules do not judge signals nobody could read.
func TestCheckScenarioUnreadPlant(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes:\n  - {name: tank, runtime: plant, plant: {script: files/t.py, step: 10ms}}\n")
	o, _ := newOrchAndLibrary(t, root, &recordingDeployer{})
	if got, want := problemsOf(t, o), []string{"script_signals_missing tank"}; !slices.Equal(got, want) {
		t.Fatalf("problems = %q, want %q", got, want)
	}
}

// TestCheckScenarioOpenPLCProgram checks a program that is missing, is no program
// or does not compile, with an authored io map too, is a problem of its node with
// the compiler's text, beside the scenario's other problems.
func TestCheckScenarioOpenPLCProgram(t *testing.T) {
	const y = "nodes:\n  - {name: p, runtime: openplc, openplc: {program: files/p.zip%s}, interfaces: [{name: can0, can: true}]}\nbuses:\n  - {name: can0, members: [{node: p, iface: can0}]}\n"
	cases := []struct{ name, io, content, message string }{
		{"missing", "", "", "files/p.zip does not exist"},
		{"missing with an io map", `, io: {level: "%ID0"}`, "", "files/p.zip does not exist"},
		{"not a program", "", "text", "files/p.zip cannot run"},
		{"does not compile", "", openPLCProject(t), "the OpenPLC project does not compile:\nlog id-heracles-"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeScenario(t, root, "demo", strings.Replace(y, "%s", tc.io, 1))
			if tc.content != "" {
				writeSource(t, root, "files/p.zip", tc.content)
			}
			o, _ := newOrchAndLibrary(t, root, &compileDeployer{recordingDeployer: &recordingDeployer{}, code: 1})
			problems, err := o.CheckScenario(t.Context(), "demo")
			if err != nil || len(problems) != 2 || problems[1].Code != scenario.CodeBusTooFewMembers {
				t.Fatalf("CheckScenario = %+v, %v; want the program's problem and the bus's", problems, err)
			}
			if p := problems[0]; p.Code != scenario.CodeOpenPLCProgramUnusable || p.Target.Name != "p" || !strings.Contains(p.Message, tc.message) {
				t.Errorf("problem = %+v, want one on p saying %q", p, tc.message)
			}
		})
	}
}

// TestCheckScenarioCompilesWithoutTheLock checks the sources can be written while
// the check compiles a project, and that a second check compiles nothing.
func TestCheckScenarioCompilesWithoutTheLock(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes:\n  - {name: p, runtime: openplc, openplc: {program: files/p.zip}}\n")
	writeSource(t, root, "files/p.zip", openPLCProject(t))
	dep := &compileDeployer{recordingDeployer: &recordingDeployer{}, code: 1}
	o, lib := newOrchAndLibrary(t, root, dep)
	o.cfg.Deployment.OpenPLCCompileTimeout = 0
	dep.onWait = func() {
		if _, err := lib.UpdateMetadata(t.Context(), "demo", revision(t, lib), "saved during the check", ""); err != nil {
			t.Errorf("a save while the check compiles = %v", err)
		}
	}
	for range 2 {
		if got, want := problemsOf(t, o), []string{"openplc_program_unusable p"}; !slices.Equal(got, want) {
			t.Fatalf("problems = %q, want %q", got, want)
		}
	}
	if len(dep.deployed) != 1 {
		t.Errorf("%d compiles, want the second check to use the remembered result", len(dep.deployed))
	}
}

// TestOpenPLCProgramMissingContext checks a build context this host lacks does
// not read as a missing file, which the API answers as a missing scenario.
func TestOpenPLCProgramMissingContext(t *testing.T) {
	dep := &recordingDeployer{buildErr: &fs.PathError{Op: "lstat", Path: "runners", Err: fs.ErrNotExist}}
	cfg := testOrchConfig(t.TempDir())
	cfg.Deployment.Images.OpenPLC.Context = "runners"
	o := newOrch(cfg, testConfigFile(cfg.Paths.ScenariosDir), Adapters{Deployer: dep}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	_, err := o.OpenPLCProgram(t.Context(), []byte(openPLCProject(t)))
	if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "lstat runners") {
		t.Fatalf("OpenPLCProgram = %v, want the build's failure without fs.ErrNotExist", err)
	}
}

// TestCheckScenarioRefusesABindOfHeraclesOwnFolders checks a bind of the home, of a
// scenarios directory kept elsewhere and of the trash beside it are refused, though
// the allowlist permits them.
func TestCheckScenarioRefusesABindOfHeraclesOwnFolders(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scenarios")
	o, _ := newOrchAndLibrary(t, root, &recordingDeployer{})
	home := t.TempDir()
	o.configFile.Path = filepath.Join(home, "config.toml")
	o.cfg.Deployment.BindMountAllowlist = []string{filepath.Dir(root), home}
	for _, path := range []string{home, filepath.Join(root, "other", "src"), filepath.Join(filepath.Dir(root), "trash")} {
		writeScenario(t, root, "demo", "nodes:\n  - {name: web, image: img, binds: [\""+path+":/x:rw\"]}\n")
		if got := problemsOf(t, o); !slices.Equal(got, []string{"bind_refused web"}) {
			t.Errorf("bind of %s: problems = %q, want it refused", path, got)
		}
	}
}
