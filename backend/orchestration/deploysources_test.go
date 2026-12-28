package orchestration

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/config"
	"heracles/backend/domain/deployment"
	"heracles/backend/domain/tutorial"
	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/session"
	"heracles/backend/orchestration/sources"
)

// gatedDeployer blocks the session's first network setup until release is
// closed, holding a deploy in its "starting" phase after Deploy returned.
type gatedDeployer struct {
	*recordingDeployer
	release chan struct{}
}

// EnsureNetwork waits for the gate, then behaves like recordingDeployer.
func (g *gatedDeployer) EnsureNetwork(ctx context.Context, name string, labels map[string]string) (docker.Network, error) {
	<-g.release
	return g.recordingDeployer.EnsureNetwork(ctx, name, labels)
}

// newOrchAndLibrary builds an orchestrator and a Library sharing one source
// coordinator, the way the composition root wires them.
func newOrchAndLibrary(t *testing.T, root string, dep deployment.Deployer) (*Orchestrator, *management.Library) {
	t.Helper()
	cfg := testOrchConfig(root)
	coord := testCoordinator(t, cfg)
	o := newOrch(cfg, testConfigFile(root), Adapters{Deployer: dep, Linker: &recordingLinker{}}, coord, slog.New(slog.DiscardHandler))
	lib := newTestLibrary(t, cfg, o, coord)
	return o, lib
}

// newTestLibrary builds the management library the composition root wires
// next to o, with no Git storage to guard.
func newTestLibrary(t *testing.T, cfg *config.AppConfig, o *Orchestrator, coord *sources.Coordinator) *management.Library {
	t.Helper()
	return management.NewLibrary(cfg, slog.New(slog.DiscardHandler), coord, runningGuard{o}, o, &tutorial.Catalog{}, noDisk{})
}

// noDisk is a management.DiskProbe these tests never reach.
type noDisk struct{}

// DiskUsage reports an empty filesystem.
func (noDisk) DiskUsage(context.Context, string) (total, free uint64, err error) { return 0, 0, nil }

// errRunning is runningGuard's refusal.
var errRunning = errors.New("the scenario is running")

// runningGuard is a RemovalGuard that refuses a scenario o runs.
type runningGuard struct{ o *Orchestrator }

// GuardRemoval runs remove unless scenario id is running.
func (g runningGuard) GuardRemoval(_ context.Context, id string, remove func() error) error {
	if g.o.IsRunning(id) {
		return errRunning
	}
	return remove()
}

// revision returns scenario id's current source revision through lib.
func revision(t *testing.T, lib *management.Library) string {
	const id = "demo"
	t.Helper()
	_, rev, err := lib.GetScenario(context.Background(), id)
	if err != nil {
		t.Fatalf("GetScenario(%q): %v", id, err)
	}
	return rev
}

const bindScenario = `
nodes:
  - name: plc1
    image: img
    binds: ["files/conf.txt:/etc/conf.txt"]
`

// TestDeployConsumesSnapshotNotLiveSources checks a deploy reads the
// sources as they were when Deploy was called: an edit saved while the
// session is still starting -- before it has read the bound file -- reaches
// the live tree, not the running deploy, and the snapshot is gone once the
// scenario is destroyed.
func TestDeployConsumesSnapshotNotLiveSources(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", bindScenario)
	conf := filepath.Join(root, "demo", "src", "files", "conf.txt")
	if err := os.MkdirAll(filepath.Dir(conf), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	dep := &gatedDeployer{recordingDeployer: &recordingDeployer{}, release: make(chan struct{})}
	o, lib := newOrchAndLibrary(t, root, dep)
	ctx := context.Background()

	if _, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if _, err := lib.PutScenarioFile(ctx, "demo", revision(t, lib), "files/conf.txt", []byte("v2")); err != nil {
		t.Fatalf("edit while starting: %v", err)
	}
	close(dep.release)

	var bound string
	deadline := time.After(2 * time.Second)
	for bound == "" {
		deployed, _ := dep.snapshot()
		for _, spec := range deployed {
			for _, b := range spec.Binds {
				if strings.HasSuffix(b, ":/etc/conf.txt:ro") {
					bound = strings.TrimSuffix(b, ":/etc/conf.txt:ro")
				}
			}
		}
		select {
		case <-deadline:
			t.Fatal("node was never deployed")
		case <-time.After(time.Millisecond):
		}
	}
	data, err := os.ReadFile(bound)
	if err != nil || string(data) != "v1" {
		t.Fatalf("deployed bind = %q, %v; want the snapshot's v1", data, err)
	}
	if live, _ := os.ReadFile(conf); string(live) != "v2" {
		t.Fatalf("live file = %q, want the saved v2", live)
	}

	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	left, err := os.ReadDir(filepath.Join(root, "demo", ".heracles", "snapshots"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("deploy snapshot survived teardown: %v", left)
	}
}

// TestDeleteRefusedInEveryDeployPhase checks Delete is refused while the
// scenario is starting, running, and paused, and allowed once it is
// destroyed, while editing stays allowed throughout.
func TestDeleteRefusedInEveryDeployPhase(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes:\n  - {name: plc1, image: img}\n")
	dep := &gatedDeployer{recordingDeployer: &recordingDeployer{}, release: make(chan struct{})}
	o, lib := newOrchAndLibrary(t, root, dep)
	ctx := context.Background()

	if _, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if err := lib.Delete(ctx, "demo", revision(t, lib)); !errors.Is(err, errRunning) {
		t.Fatalf("Delete while starting = %v, want errRunning", err)
	}
	if _, err := lib.UpdateMetadata(ctx, "demo", revision(t, lib), "edited while starting", ""); err != nil {
		t.Fatalf("edit while starting: %v", err)
	}
	close(dep.release)
	waitOrchPhase(t, o, session.PhaseRunning)
	if err := lib.Delete(ctx, "demo", revision(t, lib)); !errors.Is(err, errRunning) {
		t.Fatalf("Delete while running = %v, want errRunning", err)
	}
	if err := o.Pause(ctx, "demo"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := lib.Delete(ctx, "demo", revision(t, lib)); !errors.Is(err, errRunning) {
		t.Fatalf("Delete while paused = %v, want errRunning", err)
	}
	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if err := lib.Delete(ctx, "demo", revision(t, lib)); err != nil {
		t.Fatalf("Delete after Destroy: %v", err)
	}
}

// TestDeployAndDeleteNeverBothWin races Deploy against Delete repeatedly:
// in every round exactly one of them takes effect, never both, and a lost
// Delete leaves the scenario intact.
func TestDeployAndDeleteNeverBothWin(t *testing.T) {
	for round := range 20 {
		root := t.TempDir()
		writeScenario(t, root, "demo", "nodes: []\n")
		o, lib := newOrchAndLibrary(t, root, &recordingDeployer{})
		ctx := context.Background()
		rev := revision(t, lib)

		var wg sync.WaitGroup
		var deployErr, deleteErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, deployErr = o.Deploy(ctx, "demo", revisionFor(o, "demo"), true)
		}()
		go func() {
			defer wg.Done()
			deleteErr = lib.Delete(ctx, "demo", rev)
		}()
		wg.Wait()

		switch {
		case deployErr == nil && deleteErr == nil:
			t.Fatalf("round %d: both Deploy and Delete succeeded", round)
		case deployErr == nil:
			if !errors.Is(deleteErr, errRunning) {
				t.Fatalf("round %d: Delete after the deploy registered = %v, want errRunning", round, deleteErr)
			}
			if _, err := os.Stat(filepath.Join(root, "demo", "src", "scenario.yaml")); err != nil {
				t.Fatalf("round %d: deployed scenario's sources vanished: %v", round, err)
			}
			if err := destroy(ctx, o); err != nil {
				t.Fatalf("round %d: Destroy: %v", round, err)
			}
		case deleteErr == nil:
			if o.IsRunning("demo") {
				t.Fatalf("round %d: a deleted scenario is registered as running", round)
			}
		default:
			t.Fatalf("round %d: neither won: deploy %v, delete %v", round, deployErr, deleteErr)
		}
	}
}

// TestFailedDeployReleasesLockAndSnapshot checks a deploy refused for what the
// scenario lacks leaves no snapshot and does not block the next write.
func TestFailedDeployReleasesLockAndSnapshot(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes:\n  - name: tank\n    runtime: plant\n    plant: {script: files/x.py, step: 10ms}\n")
	o, lib := newOrchAndLibrary(t, root, &recordingDeployer{})
	ctx := context.Background()
	if err := failedDeploy(t, o); !errors.Is(err, ErrNotDeployable) {
		t.Fatalf("Deploy of a scenario that is not deploy-ready = %v, want ErrNotDeployable", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := lib.UpdateMetadata(ctx, "demo", revision(t, lib), "after a failed deploy", "")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("write after a failed deploy: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a failed deploy left the scenario locked")
	}
	left, _ := os.ReadDir(filepath.Join(root, "demo", ".heracles", "snapshots"))
	if len(left) != 0 {
		t.Fatalf("failed deploy left a snapshot: %v", left)
	}
}

// TestListCarriesRevisions checks each listed summary carries the revision
// a Delete must present.
func TestListCarriesRevisions(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes: []\n")
	o, lib := newOrchAndLibrary(t, root, &recordingDeployer{})
	summaries, err := o.List(context.Background())
	if err != nil || len(summaries) != 1 {
		t.Fatalf("List = %+v, %v", summaries, err)
	}
	if summaries[0].Revision == "" || summaries[0].Revision != revision(t, lib) {
		t.Fatalf("summary revision = %q, want the current one", summaries[0].Revision)
	}
	if err := lib.Delete(context.Background(), "demo", summaries[0].Revision); err != nil {
		t.Fatalf("Delete with the listed revision: %v", err)
	}
}

// TestDeployRunsOnlyTheRevisionSeen checks Deploy refuses a missing revision and
// one another client has superseded, naming the scenario once, before anything is
// read, snapshotted, or registered, and runs the current one.
func TestDeployRunsOnlyTheRevisionSeen(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes: []\n")
	o, lib := newOrchAndLibrary(t, root, &recordingDeployer{})
	ctx := context.Background()
	seen := revision(t, lib)
	if _, err := lib.UpdateMetadata(ctx, "demo", seen, "saved by another tab", ""); err != nil {
		t.Fatal(err)
	}
	for _, rev := range []string{"", seen} {
		want := sources.ErrStaleRevision
		if rev == "" {
			want = sources.ErrRevisionRequired
		}
		if _, err := o.Deploy(ctx, "demo", rev, true); !errors.Is(err, want) || strings.Count(err.Error(), `scenario "demo"`) > 1 {
			t.Fatalf("Deploy(%q) = %v, want %v", rev, err, want)
		}
	}
	if o.IsRunning("demo") {
		t.Fatal("a refused deploy registered a session")
	}
	left, _ := os.ReadDir(filepath.Join(root, "demo", ".heracles", "snapshots"))
	if len(left) != 0 {
		t.Fatalf("a refused deploy left a snapshot: %v", left)
	}
	if _, err := o.Deploy(ctx, "demo", revision(t, lib), true); err != nil {
		t.Fatalf("Deploy at the current revision: %v", err)
	}
	if err := destroy(ctx, o); err != nil {
		t.Fatal(err)
	}
}

// TestOpenPLCProgramRunsTheOpenPLCImage checks a project compiles in
// a one-shot container of the configured openplc-runner image, bounded by the
// configured compile timeout.
func TestOpenPLCProgramRunsTheOpenPLCImage(t *testing.T) {
	dep := &recordingDeployer{}
	o, _ := newOrchAndLibrary(t, t.TempDir(), dep)
	o.cfg.Deployment.OpenPLCCompileTimeout = time.Millisecond
	if _, err := o.OpenPLCProgram(context.Background(), []byte(openPLCProject(t))); err == nil {
		t.Fatal("a compile that never ends = nil, want an error")
	}
	if len(dep.deployed) != 1 || dep.deployed[0].Image != o.cfg.Deployment.Images.OpenPLC.Image || len(dep.removed) != 1 {
		t.Fatalf("deployed %+v, removed %v; want one openplc-runner container, removed", dep.deployed, dep.removed)
	}
}

const opcuaScenario = `
nodes:
  - name: plc1
    runtime: controller
    controller: {script: files/c.py, step: 100ms}
    protocols:
      - protocol: opcua
        role: server
        signals: {s: "ns=2;s=S"}
`

// TestDeployKeepsTheOpcuaPKIOutOfTheSources checks a deploy with a secured OPC UA
// binding issues the scenario PKI into .heracles/pki and mounts it from there, that
// the sources and their revision stay as they were, and that the next deploy finds
// the same keys.
func TestDeployKeepsTheOpcuaPKIOutOfTheSources(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", opcuaScenario)
	script := filepath.Join(root, "demo", "src", "files", "c.py")
	if err := os.MkdirAll(filepath.Dir(script), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("INPUTS = ()\nOUTPUTS = ()\n\ndef scan(io, dt):\n    pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dep := &recordingDeployer{}
	o, _ := newOrchAndLibrary(t, root, dep)
	ctx := context.Background()
	revision := revisionFor(o, "demo")
	if _, err := o.Deploy(ctx, "demo", revision, true); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	pki := filepath.Join(root, "demo", ".heracles", "pki")
	var certBind, specFile string
	deadline := time.After(2 * time.Second)
	for certBind == "" {
		deployed, _ := dep.snapshot()
		for _, spec := range deployed {
			for _, b := range spec.Binds {
				if strings.HasSuffix(b, ":/heracles/pki/node.der:ro") {
					certBind = strings.TrimSuffix(b, ":/heracles/pki/node.der:ro")
				}
				if host, ok := strings.CutSuffix(b, ":"+spec.Cmd[0]+":ro"); ok {
					specFile = host
				}
			}
		}
		select {
		case <-deadline:
			t.Fatal("the node's certificate was never mounted")
		case <-time.After(time.Millisecond):
		}
	}
	if want := filepath.Join(pki, "nodes", "plc1.der"); certBind != want {
		t.Fatalf("certificate mounted from %s, want %s", certBind, want)
	}
	// The runner has no default of its own: the spec carries the descriptor's
	compiled, err := os.ReadFile(specFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{`"port":"4840"`, `"security_policy":"Basic256Sha256"`} {
		if !strings.Contains(string(compiled), setting) {
			t.Errorf("runner spec = %s, want %s", compiled, setting)
		}
	}
	der, err := os.ReadFile(certBind)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if key, ok := cert.PublicKey.(*rsa.PublicKey); !ok || key.N.BitLen() < 2048 {
		t.Fatalf("certificate key = %T, want RSA of at least 2048 bits, as the security profiles do", cert.PublicKey)
	}
	keys := func() string {
		t.Helper()
		var all strings.Builder
		for _, f := range []string{"ca.der", "ca.key.pem", "nodes/plc1.der", "nodes/plc1.key.pem"} {
			data, err := os.ReadFile(filepath.Join(pki, f))
			if err != nil {
				t.Fatalf("the PKI lacks %s: %v", f, err)
			}
			all.Write(data)
		}
		return all.String()
	}
	issued := keys()
	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if got := revisionFor(o, "demo"); got != revision {
		t.Fatalf("revision after the deploy = %s, want %s: the deploy changed the sources", got, revision)
	}
	if _, err := o.Deploy(ctx, "demo", revision, true); err != nil {
		t.Fatalf("second Deploy: %v", err)
	}
	waitOrchPhase(t, o, session.PhaseRunning)
	if keys() != issued {
		t.Fatal("the second deploy issued other keys")
	}
	if err := destroy(ctx, o); err != nil {
		t.Fatalf("second Destroy: %v", err)
	}
}
