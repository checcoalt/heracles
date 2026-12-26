package orchestration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"heracles/backend/domain/capture"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/observer"
	"heracles/backend/orchestration/session"
)

// archivedFiles reads a gzip-compressed tar whole into path-to-content.
func archivedFiles(t *testing.T, r io.Reader) map[string][]byte {
	t.Helper()
	gz, err := gzip.NewReader(r)
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		if files[hdr.Name], err = io.ReadAll(tr); err != nil {
			t.Fatalf("read %q: %v", hdr.Name, err)
		}
	}
}

// runJSON is the part of an observer run.json these tests read.
type runJSON struct {
	ID       string           `json:"id"`
	Scenario string           `json:"scenario"`
	Source   *observer.Source `json:"source"`
	Notes    []string         `json:"notes"`
	Closed   *struct {
		Reason observer.CloseReason `json:"reason"`
	} `json:"closed"`
}

// imageScenario lays down a one-node image scenario "demo" under root.
func imageScenario(t *testing.T, root string) {
	t.Helper()
	writeScenario(t, root, "demo", `
nodes:
  - name: n1
    image: alpine:3.20
`)
}

// readRun parses the run.json of run id under root's demo scenario.
func readRun(t *testing.T, root, id string) runJSON {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "demo", observer.DirName, id, "run.json"))
	if err != nil {
		t.Fatalf("read run.json: %v", err)
	}
	var r runJSON
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("decode run.json: %v", err)
	}
	return r
}

// waitClosed polls run id until its run.json records a closing.
func waitClosed(t *testing.T, root, id string) runJSON {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if r := readRun(t, root, id); r.Closed != nil {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s never closed", id)
		}
		time.Sleep(time.Millisecond)
	}
}

// deployedRunID deploys demo, waits for the end of its startup and returns the run
// id Status reports.
func deployedRunID(t *testing.T, o *Orchestrator) string {
	t.Helper()
	rev := revisionFor(o, "demo")
	progress, err := o.Deploy(context.Background(), "demo", rev, true)
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	drainUntilClosed(t, progress.Events)
	st, err := o.Status(context.Background(), "demo")
	if err != nil {
		t.Fatalf("Status() = %v", err)
	}
	if st.RunID == "" {
		t.Fatal("Status() reports no run id")
	}
	if r := readRun(t, o.cfg.Paths.ScenariosDir, st.RunID); r.ID != st.RunID {
		t.Fatal("run.json has no id")
	}
	return st.RunID
}

// TestDeployOpensRunAndDestroyClosesIt checks a deploy opens a run that
// Status reports, records the scenario, and a Destroy closes it
// with reason destroy.
func TestDeployOpensRunAndDestroyClosesIt(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	id := deployedRunID(t, o)

	if r := readRun(t, root, id); r.Scenario != "demo" || r.Closed != nil {
		t.Fatalf("open run = %+v, want demo, not closed", r)
	}
	if run := o.CurrentRun("demo"); run == nil || run.ID != id {
		t.Fatalf("CurrentRun = %v, want %s", run, id)
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	if r := waitClosed(t, root, id); r.Closed.Reason != observer.CloseDestroy {
		t.Fatalf("reason = %q, want destroy", r.Closed.Reason)
	}
	if o.CurrentRun("demo") != nil {
		t.Fatal("the closed run is still open")
	}
}

// TestDeployWithoutRecordOpensNoRun checks a deploy not asked to record
// leaves no observer run behind: Status reports none, nothing is written
// under the scenario's runs, and Destroy still tears it down.
func TestDeployWithoutRecordOpensNoRun(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	st, err := o.Status(context.Background(), "demo")
	if err != nil || st.RunID != "" {
		t.Fatalf("Status() = %+v, %v; want no run id", st, err)
	}
	if o.CurrentRun("demo") != nil {
		t.Fatal("an unrecorded deploy registered an observer run")
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(root, "demo", observer.DirName)); err == nil && len(entries) > 0 {
		t.Fatalf("runs dir holds %d entries, want none", len(entries))
	}
}

// TestDeployRecordsAnActorScenarioAnyway checks a scenario with an actor
// node is recorded even when the deploy did not ask to: the model proxy
// writes the actor's calls into the run.
func TestDeployRecordsAnActorScenarioAnyway(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
nodes:
  - name: attacker
    image: agent:latest
    actor: true
    model_providers:
      - {name: local, base_url: "http://localhost:11434/v1", model: qwen3}
`)
	cfg := testOrchConfig(root)
	cfg.Observer.ModelProxy.Enabled = true
	cfg.Observer.ModelProxy.Listen = "0.0.0.0:8090"
	o := newOrch(cfg, testConfigFile(root), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	progress, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false)
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	for range progress.Events {
	}
	defer func() { _ = destroy(context.Background(), o) }()
	runs, err := o.ListObservedRuns(context.Background(), "demo")
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListObservedRuns() = %+v, %v; want the actor's run", runs, err)
	}
}

// fakeProvenance identifies a snapshot as a fixed provenance, or fails.
type fakeProvenance struct {
	p   domainvcs.Provenance
	err error
	// seen is whether the snapshot handed over held the scenario's sources.
	seen bool
}

func (f *fakeProvenance) SnapshotProvenance(_ context.Context, _, _ string, snap *storage.Snapshot) (domainvcs.Provenance, error) {
	_, err := os.Stat(filepath.Join(snap.SrcDir(), "scenario.yaml"))
	f.seen = err == nil
	return f.p, f.err
}

// TestDeployRecordsSourceProvenance checks a deploy records its snapshot's
// provenance in run.json, and that one that cannot be wholly computed is what was
// found of it and a note, while the deploy goes on.
func TestDeployRecordsSourceProvenance(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	prov := &fakeProvenance{p: domainvcs.Provenance{Tree: "tree-1", Commit: "commit-1", Clean: true}}
	o.UseSourceProvenance(prov)
	id := deployedRunID(t, o)
	r := readRun(t, root, id)
	if !prov.seen || r.Source == nil || *r.Source != (observer.Source{Tree: "tree-1", Commit: "commit-1", Clean: true}) {
		t.Fatalf("source = %+v (snapshot seen %v)", r.Source, prov.seen)
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}

	prov.p, prov.err = domainvcs.Provenance{Tree: "tree-2"}, errors.New("storage unavailable")
	id = deployedRunID(t, o)
	defer func() { _ = destroy(context.Background(), o) }()
	r = readRun(t, root, id)
	if r.Source == nil || *r.Source != (observer.Source{Tree: "tree-2"}) || !slices.Contains(r.Notes, "sources not identified: storage unavailable") {
		t.Fatalf("run of sources half identified = %+v", r)
	}
}

// TestDestroyNotesSourcesChangedInPlace checks a source file rewritten in
// place while the scenario runs -- which reaches the deploy's snapshot
// through the inode they share -- is noted in run.json at teardown, while a
// Heracles-style replacement by rename is not.
func TestDestroyNotesSourcesChangedInPlace(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	id := deployedRunID(t, o)
	waitOrchPhase(t, o, session.PhaseRunning)
	f, err := os.OpenFile(filepath.Join(root, "demo", "src", "scenario.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("# edited in place\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	r := waitClosed(t, root, id)
	if !slices.Contains(r.Notes, "sources changed in place since the deploy, at teardown: scenario.yaml") {
		t.Fatalf("notes = %v, want the in-place edit", r.Notes)
	}
}

// TestShutdownClosesRunAsShutdown checks the backend's shutdown closes a
// running scenario's run with reason shutdown.
func TestShutdownClosesRunAsShutdown(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	id := deployedRunID(t, o)

	if err := o.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	if r := waitClosed(t, root, id); r.Closed.Reason != observer.CloseShutdown {
		t.Fatalf("reason = %q, want shutdown", r.Closed.Reason)
	}
}

// TestFailedDeployClosesRunAsFailed checks a deploy that fails on its own
// closes its run with reason failed.
func TestFailedDeployClosesRunAsFailed(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{deployErr: errors.New("daemon refused")}, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	// The run is the only directory under observed/
	var id string
	deadline := time.Now().Add(2 * time.Second)
	for id == "" {
		entries, _ := os.ReadDir(filepath.Join(root, "demo", observer.DirName))
		if len(entries) == 1 {
			id = entries[0].Name()
		} else if time.Now().After(deadline) {
			t.Fatal("no run was opened")
		}
		time.Sleep(time.Millisecond)
	}
	if r := waitClosed(t, root, id); r.Closed.Reason != observer.CloseFailed {
		t.Fatalf("reason = %q, want failed", r.Closed.Reason)
	}
}

// TestRefusedDeployOpensNoRun checks a deploy refused before it starts (the
// scenario already running) leaves no run behind.
func TestRefusedDeployOpensNoRun(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	deployedRunID(t, o)
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); !errors.Is(err, session.ErrAlreadyRunning) {
		t.Fatalf("second Deploy() = %v, want session.ErrAlreadyRunning", err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "demo", observer.DirName))
	if len(entries) != 1 {
		t.Fatalf("observed/ holds %d runs, want 1", len(entries))
	}
	_ = destroy(context.Background(), o)
}

// oneFrameSource yields one frame, then blocks until closed.
type oneFrameSource struct {
	sent   atomic.Bool
	closed chan struct{}
	once   sync.Once
}

// ReadPacket returns the frame once, then blocks until Close.
func (s *oneFrameSource) ReadPacket() (capture.Packet, error) {
	if s.sent.CompareAndSwap(false, true) {
		return capture.Packet{Data: []byte{0xde, 0xad}, Timestamp: time.Now(), Length: 2}, nil
	}
	<-s.closed
	return capture.Packet{}, os.ErrClosed
}

// Stop unblocks ReadPacket.
func (s *oneFrameSource) Stop() { _ = s.Close() }

// Close unblocks ReadPacket.
func (s *oneFrameSource) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// Dropped reports no loss.
func (s *oneFrameSource) Dropped() uint64 { return 0 }

// recordingOpener records the endpoints it opened and hands out
// oneFrameSources.
type recordingOpener struct {
	mu      sync.Mutex
	opened  []string
	sources []*oneFrameSource
}

// Open records netns and iface, suffixed "|in" for a reception-only
// capture, and returns a fresh source.
func (o *recordingOpener) Open(_ context.Context, netns, iface string, inbound bool) (capture.Source, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	key := netns + "|" + iface
	if inbound {
		key += "|in"
	}
	o.opened = append(o.opened, key)
	src := &oneFrameSource{closed: make(chan struct{})}
	o.sources = append(o.sources, src)
	return src, nil
}

// TestDeployCapturesLinks checks a deploy captures every wired link on both
// endpoints into the run's pcap tree, and Destroy closes the captures.
func TestDeployCapturesLinks(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
nodes:
    - {name: a, image: img, interfaces: [{name: eth1}]}
    - {name: b, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: b
          iface: eth1
`)
	cfg := testOrchConfig(root)
	opener := &recordingOpener{}
	o := newOrch(cfg, testConfigFile(root), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}, Capturer: opener}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	id := deployedRunID(t, o)

	pcapPath := filepath.Join(root, "demo", observer.DirName, id, "pcap", "a", "eth1-000001.pcap")
	deadline := time.Now().Add(2 * time.Second)
	for {
		if info, err := os.Stat(pcapPath); err == nil && info.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no capture written at %s", pcapPath)
		}
		time.Sleep(time.Millisecond)
	}
	opener.mu.Lock()
	opened := append([]string(nil), opener.opened...)
	opener.mu.Unlock()
	want := []string{"/proc/ns/id-" + demoContainer(o, "a") + "|eth1", "/proc/ns/id-" + demoContainer(o, "b") + "|eth1"}
	if !slices.Equal(opened, want) {
		t.Fatalf("opened = %q, want %q", opened, want)
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	opener.mu.Lock()
	defer opener.mu.Unlock()
	for _, src := range opener.sources {
		select {
		case <-src.closed:
		default:
			t.Fatal("Destroy left a capture open")
		}
	}
}

// TestRemoveNodeRecapturesLinks checks rebuilding a node captures its links
// again on both endpoints, since recreating a veth ends both captures.
func TestRemoveNodeRecapturesLinks(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
nodes:
    - {name: plc1, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}]}
    - {name: sim1, image: img, interfaces: [{name: eth1, address: 10.0.0.2/24}]}
links:
    - endpoints:
        - node: plc1
          iface: eth1
        - node: sim1
          iface: eth1
`)
	cfg := testOrchConfig(root)
	opener := &recordingOpener{}
	o := newOrch(cfg, testConfigFile(root), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}, Capturer: opener}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)

	if err := o.RemoveNode(context.Background(), "demo", "sim1"); err != nil {
		t.Fatalf("RemoveNode() = %v", err)
	}
	opener.mu.Lock()
	defer opener.mu.Unlock()
	want := []string{
		"/proc/ns/id-" + demoContainer(o, "plc1") + "|eth1", "/proc/ns/id-" + demoContainer(o, "sim1") + "|eth1",
		"/proc/ns/id-" + demoContainer(o, "plc1") + "|eth1", "/proc/ns/id-" + demoContainer(o, "sim1") + "|eth1",
	}
	if !slices.Equal(opener.opened, want) {
		t.Fatalf("opened = %q, want both ends captured again", opener.opened)
	}
}

// TestDeploySamplesSignals checks a scenario with signals has the twin's
// values sampled into its run, one JSON line per tick, each at its moment on
// CLOCK_MONOTONIC.
func TestDeploySamplesSignals(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: level
nodes:
  - name: n1
    image: alpine:3.20
`)
	before := monotonicNow(t)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	id := deployedRunID(t, o)
	waitOrchPhase(t, o, session.PhaseRunning)

	path := filepath.Join(root, "demo", observer.DirName, id, "signals-000001.jsonl")
	deadline := time.Now().Add(2 * time.Second)
	var data []byte
	for {
		var err error
		if data, err = os.ReadFile(path); err == nil && bytes.Contains(data, []byte(`"level":{"value":`)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no signal sample written at %s", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
	after := monotonicNow(t)
	var line struct {
		Monotonic time.Duration `json:"monotonic_ns"`
	}
	if err := json.Unmarshal(data[:bytes.IndexByte(data, '\n')], &line); err != nil {
		t.Fatalf("decode the first sample: %v", err)
	}
	if line.Monotonic < before || line.Monotonic > after {
		t.Fatalf("monotonic_ns = %d, want within [%d, %d]", line.Monotonic, before, after)
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
}

// monotonicNow reads CLOCK_MONOTONIC, the clock a signals line is on.
func monotonicNow(t *testing.T) time.Duration {
	t.Helper()
	now, err := signalloop.MonotonicNow()
	if err != nil {
		t.Fatal(err)
	}
	return now
}

// TestDeployFollowsNodeLogs checks every deployed node's container log is
// copied into its run's logs/<node>/ stream.
func TestDeployFollowsNodeLogs(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	id := deployedRunID(t, o)

	path := filepath.Join(root, "demo", observer.DirName, id, "logs", "n1", "n1-000001.log")
	deadline := time.Now().Add(2 * time.Second)
	for {
		if data, err := os.ReadFile(path); err == nil && string(data) == "log id-"+demoContainer(o, "n1") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("node log not written at %s", path)
		}
		time.Sleep(time.Millisecond)
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
}

// TestDestroyCollectsNodeFiles checks the run keeps a copied file both as the
// container got it at deploy (seeds/) and as the node left it at teardown
// (files/), and records as a note an actor workspace the container does not
// have.
func TestDestroyCollectsNodeFiles(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
nodes:
  - name: plc
    image: img
    binds: ["notes.md:/srv/notes.md:copy"]
  - name: agent
    image: img
    actor: true
    model_providers:
      - {name: local, base_url: "http://localhost:11434/v1", model: qwen3}
`)
	if err := os.WriteFile(filepath.Join(root, "demo", "src", "notes.md"), []byte("authored"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := testOrchConfig(root)
	cfg.Observer.ActorWorkspace = "/home/agent/workspace"
	cfg.Observer.ModelProxy.Enabled = true
	cfg.Observer.ModelProxy.Listen = "0.0.0.0:8090"
	dep := &recordingDeployer{files: map[string]string{"/srv/notes.md": "changed by the node"}}
	o := newOrch(cfg, testConfigFile(root), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	id := deployedRunID(t, o)
	waitOrchPhase(t, o, session.PhaseRunning)

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	runDir := filepath.Join(root, "demo", observer.DirName, id)
	seeded, err := os.ReadFile(filepath.Join(runDir, "seeds", "plc", "srv", "notes.md"))
	if err != nil || string(seeded) != "authored" {
		t.Fatalf("recorded seed = %q, %v; want the authored content", seeded, err)
	}
	got, err := os.ReadFile(filepath.Join(runDir, "files", "plc", "srv", "notes.md"))
	if err != nil || string(got) != "changed by the node" {
		t.Fatalf("collected file = %q, %v", got, err)
	}
	data, err := os.ReadFile(filepath.Join(runDir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("agent:/home/agent/workspace not copied")) {
		t.Fatalf("run.json has no note for the missing workspace:\n%s", data)
	}
}

// TestDeployRecordsSpecs checks the run keeps what the deploy compiled for
// a node under specs/, by its name in var/specs/: here a scenario file it
// mounts read-only.
func TestDeployRecordsSpecs(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
nodes:
  - name: plc
    image: img
    binds: ["files/conf.txt:/etc/conf.txt"]
`)
	if err := os.MkdirAll(filepath.Join(root, "demo", "src", "files"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "demo", "src", "files", "conf.txt"), []byte("authored"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := testOrchConfig(root)
	o := newOrch(cfg, testConfigFile(root), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	id := deployedRunID(t, o)
	waitOrchPhase(t, o, session.PhaseRunning)
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	runDir := filepath.Join(root, "demo", observer.DirName, id)
	spec, err := os.ReadFile(filepath.Join(runDir, "specs", "plc%2Ffiles%2Fconf.txt"))
	if err != nil || string(spec) != "authored" {
		t.Fatalf("recorded spec = %q, %v; want the staged file", spec, err)
	}
}

// TestASeedThatIsNotRecordedIsNoted checks a copied file the run cannot take leaves the
// deploy running and is recorded as a note in run.json.
func TestASeedThatIsNotRecordedIsNoted(t *testing.T) {
	root := t.TempDir()
	// A name longer than any file's cannot be recorded
	long := strings.Repeat("x", 300)
	writeScenario(t, root, "demo", `
nodes:
  - name: plc
    image: img
    binds: ["notes.md:/srv/`+long+`:copy"]
`)
	if err := os.WriteFile(filepath.Join(root, "demo", "src", "notes.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	id := deployedRunID(t, o)
	waitOrchPhase(t, o, session.PhaseRunning)
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "demo", observer.DirName, id, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("plc:/srv/"+long+" seed not recorded")) {
		t.Fatalf("run.json has no note for the unrecorded seed:\n%s", data)
	}
}

// TestObservedRunsLifecycle checks Control lists a running scenario's run
// as in progress, refuses to delete it, serves its files, and once the
// scenario is destroyed deletes it.
func TestObservedRunsLifecycle(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	ctx := context.Background()
	first := deployedRunID(t, o)

	runs, err := o.ListObservedRuns(ctx, "")
	if err != nil || len(runs) != 1 || runs[0].ID != first || !runs[0].InProgress || runs[0].Scenario != "demo" {
		t.Fatalf("ListObservedRuns = %+v, %v", runs, err)
	}
	ref := []ObservedRunRef{{Scenario: "demo", RunID: first}}
	if _, err := o.DeleteObservedRuns(ctx, ref); !errors.Is(err, ErrRunInProgress) {
		t.Fatalf("deleting the live run = %v, want ErrRunInProgress", err)
	}

	run, files, err := o.GetObservedRun(ctx, "demo", first)
	if err != nil || len(files) == 0 || run.ID != first || !run.InProgress {
		t.Fatalf("GetObservedRun = %+v, %v, %v", run, files, err)
	}
	if _, _, err := o.GetObservedRun(ctx, "demo", "missing"); !errors.Is(err, observer.ErrRunNotFound) {
		t.Fatalf("GetObservedRun of a missing run = %v, want ErrRunNotFound", err)
	}
	rc, err := o.DownloadObservedFile(ctx, "demo", first, "run.json", 0)
	if err != nil {
		t.Fatalf("DownloadObservedFile: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Contains(data, []byte(first)) {
		t.Fatalf("run.json = %s", data)
	}
	if rc, err = o.DownloadObservedFile(ctx, "demo", first, "run.json", int64(len(data)-2)); err != nil {
		t.Fatal(err)
	}
	if tail, err := io.ReadAll(rc); err != nil || !bytes.Equal(tail, data[len(data)-2:]) {
		t.Fatalf("run.json from its last bytes on = %q, %v", tail, err)
	}
	_ = rc.Close()
	if _, err := o.DownloadObservedFile(ctx, "demo", first, "../../src/scenario.yaml", 0); !errors.Is(err, observer.ErrFileNotFound) {
		t.Fatalf("escaping download = %v", err)
	}
	// The run in progress downloads whole, as a snapshot holding its run.json
	arc, err := o.DownloadObservedRun(ctx, "demo", first)
	if err != nil {
		t.Fatalf("DownloadObservedRun: %v", err)
	}
	archived := archivedFiles(t, arc)
	_ = arc.Close()
	if !bytes.Contains(archived["run.json"], []byte(first)) {
		t.Fatalf("archived run.json = %s", archived["run.json"])
	}
	for _, f := range files {
		if _, ok := archived[f.Path]; !ok {
			t.Errorf("archive lacks %q, which the listing has", f.Path)
		}
	}
	if _, err := o.DownloadObservedRun(ctx, "demo", "../../src"); !errors.Is(err, observer.ErrRunNotFound) {
		t.Fatalf("escaping run download = %v", err)
	}

	if err := destroy(ctx, o); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, root, first)
	if runs, _ := o.ListObservedRuns(ctx, "demo"); len(runs) != 1 || runs[0].InProgress || runs[0].Closed == nil || runs[0].Closed.Reason != observer.CloseDestroy {
		t.Fatalf("closed run = %+v", runs)
	}
	freed, err := o.DeleteObservedRuns(ctx, ref)
	if err != nil || freed <= 0 {
		t.Fatalf("delete by name = %d, %v", freed, err)
	}
	if runs, _ := o.ListObservedRuns(ctx, "demo"); len(runs) != 0 {
		t.Fatalf("runs after delete = %+v", runs)
	}
}

// TestDeleteObservedRuns checks a deletion removes the named runs, one named twice or
// already gone counting as deleted, deletes nothing when one is in progress, and does
// nothing for no name.
func TestDeleteObservedRuns(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	ctx := context.Background()
	open := func(age time.Duration) ObservedRunRef {
		run, err := observer.Open(ctx, filepath.Join(root, "demo"), "demo", nil, time.Now().Add(-age), 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		return ObservedRunRef{Scenario: "demo", RunID: run.ID}
	}
	first, second, third := open(3*time.Hour), open(2*time.Hour), open(time.Hour)
	live := ObservedRunRef{Scenario: "demo", RunID: deployedRunID(t, o)}
	remaining := func() (ids []string) {
		runs, err := o.ListObservedRuns(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range runs {
			ids = append(ids, r.ID)
		}
		return ids
	}

	if _, err := o.DeleteObservedRuns(ctx, []ObservedRunRef{first, live}); !errors.Is(err, ErrRunInProgress) {
		t.Fatalf("deleting the live run = %v, want ErrRunInProgress", err)
	}
	if freed, err := o.DeleteObservedRuns(ctx, nil); err != nil || freed != 0 || len(remaining()) != 4 {
		t.Fatalf("after a refusal and an empty request = %v (%d, %v), want every run", remaining(), freed, err)
	}
	freed, err := o.DeleteObservedRuns(ctx, []ObservedRunRef{first, {Scenario: "demo", RunID: "gone"}, first, second})
	if err != nil || freed <= 0 {
		t.Fatalf("DeleteObservedRuns = %d, %v", freed, err)
	}
	if got := remaining(); !slices.Equal(got, []string{live.RunID, third.RunID}) {
		t.Fatalf("remaining = %v, want %v", got, []string{live.RunID, third.RunID})
	}
	if _, err := o.ListObservedRuns(ctx, "../bad"); err == nil {
		t.Fatal("an invalid scenario id was accepted")
	}
}

// TestARunThatEndsWhileItIsReadIsNotCutShort checks a run whose scenario leaves the
// registry between the read of its run.json and the answer is reported in progress.
func TestARunThatEndsWhileItIsReadIsNotCutShort(t *testing.T) {
	o := newTestOrch(t, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	read := observer.RunInfo{Record: observer.Record{ID: "r1"}}
	if got := o.observedRun("demo", read, "r1"); !got.InProgress || got.Scenario != "demo" {
		t.Errorf("run being written before the read = %+v, want it in progress", got)
	}
	if got := o.observedRun("demo", read, ""); got.InProgress {
		t.Errorf("run nobody writes = %+v, want it not in progress", got)
	}
	read.Closed = &observer.Closing{Reason: observer.CloseDestroy}
	if got := o.observedRun("demo", read, "r1"); got.InProgress {
		t.Errorf("closed run = %+v, want it not in progress", got)
	}
}

// TestARecordedScenarioPausesOnAFullDisk checks the configured thresholds reach the
// scenario: it warns under diagnostics.min_free_bytes and is paused under
// observer.min_free_bytes, told in its status, and only a recorded one is.
func TestARecordedScenarioPausesOnAFullDisk(t *testing.T) {
	root := t.TempDir()
	imageScenario(t, root)
	cfg := testOrchConfig(root)
	cfg.Diagnostics.MinFreeBytes, cfg.Observer.MinFreeBytes, cfg.Observer.SpaceCheckInterval = 1000, 100, time.Millisecond
	disk := newFakeDisk(1 << 30)
	o := newOrch(cfg, testConfigFile(root), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}, Disk: disk}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	id := deployedRunID(t, o)
	waitOrchPhase(t, o, session.PhaseRunning)
	if got := disk.dir.Load(); got != o.CurrentRun("demo").Dir {
		t.Fatalf("disk watched = that of %v, want the run's", got)
	}
	// Between the two thresholds of the configuration: told, not paused
	disk.free.Store(500)
	evs, err := o.Events(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	for e := range evs {
		if strings.Contains(e.Message, "500 B free; the scenario is paused under 100 B") {
			break
		}
	}
	disk.free.Store(50)
	waitOrchPhase(t, o, session.PhasePaused)
	st, err := o.Status(t.Context(), "demo")
	if err != nil || !strings.Contains(st.PauseReason, "less than 100 B free") {
		t.Fatalf("status = %+v, %v; want the reason of the pause", st, err)
	}
	if err := o.Resume(t.Context(), "demo"); !errors.Is(err, session.ErrNoSpace) {
		t.Fatalf("Resume = %v, want ErrNoSpace", err)
	}
	if err := destroy(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, root, id)
}
