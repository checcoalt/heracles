package orchestration

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/deployment"
	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/orchestration/session"
)

// imageNode is a scenario of one node that builds an image.
const imageNode = `
nodes:
  - name: r1
    runtime: network
    image: {packages: {apt: [tcpdump]}}
    interfaces: [{name: eth1}]
`

// chattyDeployer prints many lines at each image build, as Docker does.
type chattyDeployer struct {
	*recordingDeployer
	lines int
}

// Build prints d.lines numbered lines.
func (d *chattyDeployer) Build(_ context.Context, spec docker.BuildSpec) error {
	for i := range d.lines {
		spec.Output(fmt.Sprintf("line %d", i))
	}
	return nil
}

// slowTeardownDeployer holds the removal of the scenario's network, the last
// step of a teardown, until release closes; entered receives when it begins.
type slowTeardownDeployer struct {
	*recordingDeployer
	entered, release chan struct{}
}

// RemoveNetwork waits for release.
func (d *slowTeardownDeployer) RemoveNetwork(context.Context, string) error {
	d.entered <- struct{}{}
	<-d.release
	return nil
}

// orchOver builds an orchestrator over dep for a scenario "demo" with content yaml.
func orchOver(t *testing.T, root, yaml string, dep deployment.Deployer) *Orchestrator {
	t.Helper()
	writeScenario(t, root, "demo", yaml)
	cfg := testOrchConfig(root)
	o := newOrch(cfg, testConfigFile(root), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	shutdownAtCleanup(t, o)
	return o
}

// messages reads stream to its end, pausing before each event when slow, and
// returns what the events say.
func messages(t *testing.T, stream <-chan events.Event, slow time.Duration) []string {
	t.Helper()
	var out []string
	deadline := time.After(20 * time.Second)
	for {
		time.Sleep(slow)
		select {
		case e, ok := <-stream:
			if !ok {
				return out
			}
			out = append(out, e.Message)
		case <-deadline:
			t.Fatalf("the stream never closed after %d events", len(out))
		}
	}
}

// failedDeploy deploys the demo scenario on o, recording it, and returns what the
// stream ended with, once it has.
func failedDeploy(t *testing.T, o *Orchestrator) error {
	t.Helper()
	progress, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), true)
	if err != nil {
		t.Fatalf("Deploy = %v, want it registered", err)
	}
	messages(t, progress.Events, 0)
	if o.IsRunning("demo") {
		t.Error("the stream of a failed deploy ended with the scenario still registered")
	}
	return progress.Err()
}

// eventually waits until cond holds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

// receive waits for ch to be sent to.
func receive(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("never: %s", what)
	}
}

// TestDeployStreamLosesNoEvent checks a client slower than the deploy still
// reads every line of the image builds, and "running" as the last event.
func TestDeployStreamLosesNoEvent(t *testing.T) {
	const lines = 300
	o := orchOver(t, t.TempDir(), imageNode, &chattyDeployer{&recordingDeployer{}, lines})
	progress, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false)
	if err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	got := messages(t, progress.Events, 100*time.Microsecond)
	count := 0
	for _, m := range got {
		if strings.Contains(m, ": line ") {
			count++
		}
	}
	if count%lines != 0 || count == 0 || !slices.Contains(got, "running") {
		t.Fatalf("read %d build lines of %d per image, running seen %v", count, lines, slices.Contains(got, "running"))
	}
}

// TestAStopDuringTheStartupIsAStop checks a deploy stopped while it starts
// reports no error, on its own stream or on the stop's, shows as stopping while
// it is undone, and leaves the scenario stopped.
func TestAStopDuringTheStartupIsAStop(t *testing.T) {
	slow := &slowTeardownDeployer{&recordingDeployer{}, make(chan struct{}, 1), make(chan struct{})}
	dep := &stalledStart{slow, make(chan struct{}, 1)}
	o := orchOver(t, t.TempDir(), failureScenario, dep)
	deploy, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false)
	if err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	receive(t, "a node starts", dep.started)
	stop, err := o.Destroy(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Destroy = %v", err)
	}
	receive(t, "the network goes", slow.entered)
	if phase, _ := listed(t, o); phase != session.PhaseStopping {
		t.Errorf("phase while the deploy is undone = %v, want stopping", phase)
	}
	close(slow.release)
	for name, p := range map[string]Progress{"deploy": deploy, "stop": stop} {
		got := messages(t, p.Events, 0)
		if last := got[len(got)-1]; last != "stopped" || strings.Contains(strings.Join(got, "\n"), "canceled") {
			t.Errorf("%s stream = %q, want it to end with stopped and no error", name, got)
		}
		if err := p.Err(); err != nil {
			t.Errorf("%s ended with %v, want no error", name, err)
		}
	}
	if phase, failure := listed(t, o); phase != session.PhaseStopped || failure != "" {
		t.Errorf("listed %v, %q; want stopped", phase, failure)
	}
}

// stalledStart is a deployer whose containers never finish starting.
type stalledStart struct {
	*slowTeardownDeployer
	started chan struct{}
}

// Deploy says it was reached, then waits for ctx to end.
func (d *stalledStart) Deploy(ctx context.Context, _ docker.ContainerSpec) (string, error) {
	d.started <- struct{}{}
	<-ctx.Done()
	return "", ctx.Err()
}

// TestATeardownThatLeavesSomethingIsRecorded checks a stop whose containers
// survive ends with the error, and that the scenario stays failed with the
// reason, also for a backend started later, until a new deploy.
func TestATeardownThatLeavesSomethingIsRecorded(t *testing.T) {
	root := t.TempDir()
	dep := &recordingDeployer{removeErr: errors.New("remove boom")}
	o := orchOver(t, root, failureScenario, dep)
	if _, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	waitOrchPhase(t, o, session.PhaseRunning)
	stop, err := o.Destroy(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Destroy = %v", err)
	}
	messages(t, stop.Events, 0)
	if err := stop.Err(); err == nil || !strings.Contains(err.Error(), "remove boom") {
		t.Errorf("the stop ended with %v, want what it left behind", err)
	}
	restarted := orchOver(t, root, failureScenario, &recordingDeployer{})
	for name, o := range map[string]*Orchestrator{"same backend": o, "restarted backend": restarted} {
		if phase, failure := listed(t, o); phase != session.PhaseFailed || !strings.Contains(failure, "survive") {
			t.Errorf("%s lists %v, %q; want failed with the reason", name, phase, failure)
		}
	}
	if _, err := restarted.Deploy(t.Context(), "demo", revisionFor(restarted, "demo"), false); err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	waitOrchPhase(t, restarted, session.PhaseRunning)
	if err := destroy(t.Context(), restarted); err != nil {
		t.Fatal(err)
	}
	if phase, failure := listed(t, restarted); phase != session.PhaseStopped || failure != "" {
		t.Errorf("after a clean run: %v, %q; want stopped", phase, failure)
	}
}

// TestAStopWhileFailingKeepsTheFailure checks a stop pressed while a failed
// deploy is being undone changes neither the recorded reason nor why the run
// closed.
func TestAStopWhileFailingKeepsTheFailure(t *testing.T) {
	dep := &slowTeardownDeployer{&recordingDeployer{deployErr: errors.New("node boom")}, make(chan struct{}, 1), make(chan struct{})}
	o := orchOver(t, t.TempDir(), failureScenario, dep)
	if _, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	receive(t, "the deploy is undone", dep.entered)
	stop, err := o.Destroy(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Destroy = %v", err)
	}
	close(dep.release)
	messages(t, stop.Events, 0)
	if phase, failure := listed(t, o); phase != session.PhaseFailed || !strings.Contains(failure, "node boom") {
		t.Errorf("listed %v, %q; want the deploy's failure", phase, failure)
	}
	runs, err := o.ListObservedRuns(t.Context(), "demo")
	if err != nil || len(runs) != 1 || runs[0].Closed == nil || runs[0].Closed.Reason != observer.CloseFailed {
		t.Errorf("runs = %+v, %v; want one closed as failed", runs, err)
	}
	if err := stop.Err(); err != nil {
		t.Errorf("the stop left nothing behind and ended with %v", err)
	}
}

// TestAFailedDeployEndsItsStreamWithTheFailure checks any failure of the startup
// ends the stream, a refusal and a node that cannot start alike, and that the
// scenario can be deployed again as soon as the stream has ended.
func TestAFailedDeployEndsItsStreamWithTheFailure(t *testing.T) {
	o := orchOver(t, t.TempDir(), failureScenario, &recordingDeployer{deployErr: errors.New("node boom")})
	for range 20 {
		progress, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false)
		if err != nil {
			t.Fatalf("Deploy = %v", err)
		}
		messages(t, progress.Events, 0)
		if err := progress.Err(); err == nil || !strings.Contains(err.Error(), "node boom") {
			t.Fatalf("the stream ended with %v, want the failure", err)
		}
	}
}

// TestADeployCompilesOutsideTheLock checks a deploy that compiles a program
// first is registered at once: it shows as starting, the sources can be read,
// and it can be stopped.
func TestADeployCompilesOutsideTheLock(t *testing.T) {
	root := t.TempDir()
	dep := &recordingDeployer{}
	writeScenario(t, root, "demo", "nodes: []\n")
	writeSource(t, root, "files/p.zip", openPLCProject(t))
	stalled := &stalledStart{&slowTeardownDeployer{dep, make(chan struct{}, 1), closedChan()}, make(chan struct{}, 1)}
	o := orchOver(t, root, "nodes:\n  - {name: p, runtime: openplc, openplc: {program: files/p.zip}}\n", stalled)
	rev := revisionFor(o, "demo")

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err := o.Deploy(ctx, "demo", rev, false); err != nil {
		t.Fatalf("Deploy while the program compiles = %v, want it registered", err)
	}
	receive(t, "the compile begins", stalled.started)
	if phase, _ := listed(t, o); phase != session.PhaseStarting {
		t.Errorf("phase while it compiles = %v, want starting", phase)
	}
	if got := revisionFor(o, "demo"); got != rev {
		t.Errorf("the sources read %q while it compiles, want %q", got, rev)
	}
	if err := destroy(t.Context(), o); err != nil {
		t.Fatalf("Destroy = %v", err)
	}
	eventually(t, "the scenario stops", func() bool { return !o.IsRunning("demo") })
}

// closedChan is a channel that never blocks a receive.
func closedChan() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

// TestABuildTouchesNothingOfTheLastDeploy checks a build leaves the last deploy's
// failure and log as they are.
func TestABuildTouchesNothingOfTheLastDeploy(t *testing.T) {
	root := t.TempDir()
	o := orchOver(t, root, imageNode, &recordingDeployer{deployErr: errors.New("node boom")})
	failDeploy(t, o)
	logPath := filepath.Join(root, "demo", deployLogRel)
	before, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	progress, err := o.Build(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Build = %v", err)
	}
	messages(t, progress.Events, 0)
	if after, err := os.ReadFile(logPath); err != nil || string(after) != string(before) {
		t.Errorf("the build changed deploy.log to %q, %v", after, err)
	}
	if phase, failure := listed(t, o); phase != session.PhaseFailed || !strings.Contains(failure, "node boom") {
		t.Errorf("after a build: %v, %q; want the deploy's failure", phase, failure)
	}
}

// TestProgressDoesNotDependOnTheConsole checks the streams of a build and a
// deploy, and deploy.log, carry INFO events with a console that shows errors only.
func TestProgressDoesNotDependOnTheConsole(t *testing.T) {
	root := t.TempDir()
	o := orchOver(t, root, imageNode, &recordingDeployer{})
	build, err := o.Build(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Build = %v", err)
	}
	if got := messages(t, build.Events, 0); !slices.Contains(got, "build complete") {
		t.Errorf("build events = %q, want its progress", got)
	}
	deploy, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false)
	if err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	if got := messages(t, deploy.Events, 0); !slices.Contains(got, "running") {
		t.Errorf("deploy events = %q, want its progress", got)
	}
	if log, err := os.ReadFile(filepath.Join(root, "demo", deployLogRel)); err != nil || !strings.Contains(string(log), "running") {
		t.Errorf("deploy.log = %q, %v; want its progress", log, err)
	}
}

// TestStatusOfAScenarioThatIsNotRunning checks Status gives the phase List does,
// and refuses a scenario that does not exist.
func TestStatusOfAScenarioThatIsNotRunning(t *testing.T) {
	o := orchOver(t, t.TempDir(), failureScenario, &recordingDeployer{deployErr: errors.New("node boom")})
	if st, err := o.Status(t.Context(), "demo"); err != nil || st.Phase != session.PhaseStopped {
		t.Errorf("Status before any deploy = %+v, %v; want stopped", st, err)
	}
	failDeploy(t, o)
	if st, err := o.Status(t.Context(), "demo"); err != nil || st.Phase != session.PhaseFailed || !strings.Contains(st.Failure, "node boom") {
		t.Errorf("Status after a failed deploy = %+v, %v; want failed with the reason", st, err)
	}
	if _, err := o.Status(t.Context(), "ghost"); !errors.Is(err, ErrScenarioNotFound) {
		t.Errorf("Status(ghost) = %v, want ErrScenarioNotFound", err)
	}
}

// waitingBuild is a deployer whose builds wait for their context to end.
type waitingBuild struct {
	*recordingDeployer
	began chan struct{}
}

// Build says it began, then waits.
func (d *waitingBuild) Build(ctx context.Context, _ docker.BuildSpec) error {
	d.began <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

// TestABuildWhoseClientLeavesIsCancelled checks a build ends with its client and is
// told as cancelled, not failed.
func TestABuildWhoseClientLeavesIsCancelled(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", imageNode)
	dep := &waitingBuild{&recordingDeployer{}, make(chan struct{}, 8)}
	cfg := testOrchConfig(root)
	var logs syncBuffer
	o := newOrch(cfg, testConfigFile(cfg.Paths.ScenariosDir), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.NewTextHandler(&logs, nil)))
	ctx, cancel := context.WithCancel(t.Context())
	progress, err := o.Build(ctx, "demo")
	if err != nil {
		t.Fatalf("Build = %v", err)
	}
	receive(t, "an image build begins", dep.began)
	cancel()
	messages(t, progress.Events, 0)
	eventually(t, "the console tells how the build ended", func() bool { return strings.Contains(logs.String(), "msg=\"build cancelled\"") })
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("a cancelled build logged an error:\n%s", logs.String())
	}
}

// TestEventsFromTheFirst checks who follows a scenario that already runs reads its
// deploy's events from the first, and then what happens, to the end of the teardown.
func TestEventsFromTheFirst(t *testing.T) {
	o := orchOver(t, t.TempDir(), failureScenario, &recordingDeployer{})
	deploy, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false)
	if err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	started := messages(t, deploy.Events, 0)
	stream, err := o.Events(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Events = %v", err)
	}
	if err := destroy(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	got := messages(t, stream, 0)
	if len(got) < len(started) || !slices.Equal(got[:len(started)], started) || got[len(got)-1] != "stopped" {
		t.Errorf("events = %q, want the deploy's %q, then the teardown's", got, started)
	}
}

// TestWhatATeardownLeavesKeepsItsPorts checks the ports of a scenario whose
// containers survived stay its own: a check of it finds no other program there, so it
// can be deployed again, while one of another scenario names the holder.
func TestWhatATeardownLeavesKeepsItsPorts(t *testing.T) {
	probe := &fakePortProbe{taken: map[string]bool{}}
	o := newPortOrch(t, probe)
	dep := &recordingDeployer{removeErr: errors.New("remove boom")}
	o.deployer = dep
	if _, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	waitOrchPhase(t, o, session.PhaseRunning)
	if err := destroy(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	probe.mu.Lock()
	probe.taken["127.0.0.1:8086/tcp"] = true
	probe.mu.Unlock()
	if problems, err := o.CheckScenario(t.Context(), "demo"); err != nil || len(problems) != 0 {
		t.Errorf("CheckScenario = %+v, %v; want nothing in the way of the next deploy", problems, err)
	}
	writeScenario(t, o.cfg.Paths.ScenariosDir, "plant", `nodes: [{name: historian, image: img, published_ports: ["8086:80"]}]`)
	problems, err := o.CheckScenario(t.Context(), "plant")
	if err != nil || len(problems) != 1 || !strings.Contains(problems[0].Message, `scenario "demo"`) {
		t.Errorf("CheckScenario(plant) = %+v, %v; want the port held by demo", problems, err)
	}
}

// dirtyDemo runs the demo scenario of newPortOrch and stops it, its containers
// surviving, and returns the deployer that then removes them at a sweep.
func dirtyDemo(t *testing.T) (*Orchestrator, *recordingDeployer) {
	t.Helper()
	o := newPortOrch(t, &fakePortProbe{})
	dep := &recordingDeployer{removeErr: errors.New("remove boom")}
	o.deployer = dep
	if _, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	waitOrchPhase(t, o, session.PhaseRunning)
	if err := destroy(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	if phase, _ := listed(t, o); phase != session.PhaseFailed || !o.claims.Held("127.0.0.1:8086/tcp") {
		t.Fatalf("after a dirty teardown: %v, port held %v; want failed, holding it", phase, o.claims.Held("127.0.0.1:8086/tcp"))
	}
	return o, dep
}

// onSweep makes dep call f at its next sweeps.
func onSweep(dep *recordingDeployer, f func(context.Context) error) {
	dep.mu.Lock()
	defer dep.mu.Unlock()
	dep.onSweep = f
}

// TestADeployFirstClearsWhatWasLeft checks a deploy removes the containers of the
// scenario's earlier runs, by this home's and its labels, before it looks for its ports
// and starts anything, and that the scenario is then sound again.
func TestADeployFirstClearsWhatWasLeft(t *testing.T) {
	o, dep := dirtyDemo(t)
	probe := &fakePortProbe{}
	o.portProbe = probe
	dep.mu.Lock()
	before := len(dep.deployed)
	dep.swept, dep.removeErr = nil, nil
	dep.mu.Unlock()
	onSweep(dep, func(context.Context) error {
		if deployed, _ := dep.snapshot(); len(deployed) != before || len(probe.probes()) != 0 {
			t.Error("the deploy started nodes or looked for its ports before it cleared what was left")
		}
		return nil
	})
	if _, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	waitOrchPhase(t, o, session.PhaseRunning)
	want := map[string]string{docker.HomeLabel: o.home, docker.ScenarioLabel: "demo"}
	if len(dep.swept) != 1 || !maps.Equal(dep.swept[0], want) {
		t.Errorf("swept %v, want %v once", dep.swept, want)
	}
	if err := destroy(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	if phase, _ := listed(t, o); phase != session.PhaseStopped || o.claims.Held("127.0.0.1:8086/tcp") {
		t.Errorf("after a clean run: %v, port held %v; want stopped, holding nothing", phase, o.claims.Held("127.0.0.1:8086/tcp"))
	}
}

// TestAFailedSweep checks a deploy that cannot clear what
// an earlier run left, or is stopped while it does, leaves the scenario failed and
// holding its ports: the containers still are there.
func TestAFailedSweep(t *testing.T) {
	t.Run("fails", func(t *testing.T) {
		o, dep := dirtyDemo(t)
		onSweep(dep, func(context.Context) error { return errors.New("sweep boom") })
		if err := failedDeploy(t, o); err == nil || !strings.Contains(err.Error(), "sweep boom") {
			t.Errorf("the deploy ended with %v, want the sweep's failure", err)
		}
		if phase, failure := listed(t, o); phase != session.PhaseFailed || !strings.Contains(failure, "sweep boom") {
			t.Errorf("listed %v, %q; want failed for the sweep", phase, failure)
		}
		if !o.claims.Held("127.0.0.1:8086/tcp") {
			t.Error("the ports are given back while the container that has them survives")
		}
	})
	t.Run("stopped", func(t *testing.T) {
		o, dep := dirtyDemo(t)
		sweeping := make(chan struct{}, 1)
		onSweep(dep, func(ctx context.Context) error {
			sweeping <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		})
		progress, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false)
		if err != nil {
			t.Fatalf("Deploy = %v", err)
		}
		receive(t, "the sweep begins", sweeping)
		if err := destroy(t.Context(), o); err != nil {
			t.Fatal(err)
		}
		messages(t, progress.Events, 0)
		if err := progress.Err(); err != nil {
			t.Errorf("a stopped deploy ended with %v", err)
		}
		if phase, failure := listed(t, o); phase != session.PhaseFailed || !strings.Contains(failure, "survive") {
			t.Errorf("listed %v, %q; want failed for what was left", phase, failure)
		}
		if !o.claims.Held("127.0.0.1:8086/tcp") {
			t.Error("the ports are given back while the container that has them survives")
		}
	})
}

// TestClearLeftovers checks what a failed run left goes before its scenario is
// removed, with its ports; that a failure to clear it is returned, holding them; and
// that a scenario that did not fail asks Docker nothing.
func TestClearLeftovers(t *testing.T) {
	o, dep := dirtyDemo(t)
	onSweep(dep, func(context.Context) error { return errors.New("sweep boom") })
	if err := o.ClearLeftovers(t.Context(), "demo"); err == nil || !strings.Contains(err.Error(), "sweep boom") || !o.claims.Held("127.0.0.1:8086/tcp") {
		t.Errorf("ClearLeftovers = %v, port held %v; want the failure, the port held", err, o.claims.Held("127.0.0.1:8086/tcp"))
	}
	onSweep(dep, nil)
	if err := o.ClearLeftovers(t.Context(), "demo"); err != nil || o.claims.Held("127.0.0.1:8086/tcp") {
		t.Errorf("ClearLeftovers = %v, port held %v; want the port free", err, o.claims.Held("127.0.0.1:8086/tcp"))
	}
	dep.setDown(errors.New("docker down"))
	if err := o.ClearLeftovers(t.Context(), "demo"); err != nil {
		t.Errorf("ClearLeftovers of a scenario that is stopped = %v, want nothing asked", err)
	}
}

// TestAScenarioIsRemovedWithoutDocker checks a daemon that is unreachable, or does
// not answer in time, does not keep the user from removing a scenario that failed.
func TestAScenarioIsRemovedWithoutDocker(t *testing.T) {
	for name, sweep := range map[string]func(context.Context) error{
		"unreachable": func(context.Context) error { return session.ErrDockerUnreachable },
		"hung":        func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
	} {
		t.Run(name, func(t *testing.T) {
			o, dep := dirtyDemo(t)
			cfg := *o.cfg
			cfg.Deployment.CleanupTimeout = 20 * time.Millisecond
			o.cfg = &cfg
			onSweep(dep, sweep)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if err := o.ClearLeftovers(ctx, "demo"); err != nil || o.claims.Held("127.0.0.1:8086/tcp") {
				t.Errorf("ClearLeftovers = %v, port held %v; want the scenario free to go", err, o.claims.Held("127.0.0.1:8086/tcp"))
			}
		})
	}
}

// oneFails is a deployer whose second node fails once the first one is starting,
// which goes on until its context ends.
type oneFails struct {
	*recordingDeployer
	calls    atomic.Int64
	starting chan struct{}
}

// Deploy waits, or fails.
func (d *oneFails) Deploy(ctx context.Context, _ docker.ContainerSpec) (string, error) {
	if d.calls.Add(1) == 1 {
		close(d.starting)
		<-ctx.Done()
		return "", ctx.Err()
	}
	<-d.starting
	return "", errors.New("node boom")
}

// TestAFailedNodeEndsTheOthersStart checks a node that fails ends the deploy without
// waiting for the ones still starting, which no Stop needs to cut short.
func TestAFailedNodeEndsTheOthersStart(t *testing.T) {
	dep := &oneFails{recordingDeployer: &recordingDeployer{}, starting: make(chan struct{})}
	o := orchOver(t, t.TempDir(), "nodes:\n  - {name: a, image: img}\n  - {name: b, image: img}\n", dep)
	if err := failedDeploy(t, o); err == nil || !strings.Contains(err.Error(), "node boom") {
		t.Errorf("the deploy ended with %v, want the node's failure", err)
	}
	if phase, failure := listed(t, o); phase != session.PhaseFailed || !strings.Contains(failure, "node boom") {
		t.Errorf("listed %v, %q; want failed for the node", phase, failure)
	}
}

// TestAStopEndsTheWaitForAnImagePrune checks a deploy and a build that wait for a prune
// of the images end when they are stopped, while the prune goes on.
func TestAStopEndsTheWaitForAnImagePrune(t *testing.T) {
	pruning := &waitingPrune{&recordingDeployer{}, make(chan struct{}, 1), make(chan struct{})}
	o := orchOver(t, t.TempDir(), imageNode, pruning)
	pruned := make(chan error, 1)
	go func() {
		_, err := o.PruneDocker(context.WithoutCancel(t.Context()), DockerImages)
		pruned <- err
	}()
	receive(t, "the prune begins", pruning.began)
	deploy, err := o.Deploy(t.Context(), "demo", revisionFor(o, "demo"), false)
	if err != nil {
		t.Fatalf("Deploy = %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stop, err := o.Destroy(ctx, "demo")
	if err != nil {
		t.Fatalf("Destroy = %v", err)
	}
	if got := messages(t, stop.Events, 0); len(got) == 0 || got[len(got)-1] != "stopped" || stop.Err() != nil {
		t.Errorf("the stop told %q and ended with %v, want it stopped during the prune", got, stop.Err())
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("the stop waited for the prune: %v", err)
	}
	messages(t, deploy.Events, 0)
	buildCtx, leave := context.WithCancel(t.Context())
	build, err := o.Build(buildCtx, "demo")
	if err != nil {
		t.Fatalf("Build = %v", err)
	}
	leave()
	messages(t, build.Events, 0)
	if err := build.Err(); !errors.Is(err, context.Canceled) {
		t.Errorf("the build ended with %v, want it cancelled", err)
	}
	close(pruning.release)
	if err := <-pruned; err != nil {
		t.Errorf("PruneDocker = %v", err)
	}
	if _, err := o.PruneDocker(t.Context(), DockerImages); err != nil {
		t.Errorf("a prune after them = %v, want nothing held", err)
	}
}

// waitingPrune is a deployer whose first prune lasts until release closes.
type waitingPrune struct {
	*recordingDeployer
	began, release chan struct{}
}

// Prune says it began, then waits.
func (d *waitingPrune) Prune(ctx context.Context, kind docker.ResourceKind) (docker.PruneResult, error) {
	select {
	case d.began <- struct{}{}:
	default:
	}
	<-d.release
	return d.recordingDeployer.Prune(ctx, kind)
}
