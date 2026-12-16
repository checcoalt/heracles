package orchestration

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// linkedDemo is a two-node scenario with one wired link, so every operation
// on a running scenario has something to act on.
const linkedDemo = `
id: demo
signals:
    - id: s
nodes:
    - {name: rtu, image: img, interfaces: [{name: eth1}]}
    - {name: scada, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: rtu
          iface: eth1
        - node: scada
          iface: eth1
`

// unreachableDaemonError returns the error the Docker SDK gives a call with
// no daemon behind its socket.
func unreachableDaemonError(t *testing.T) error {
	t.Helper()
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "absent.sock"))
	client, err := docker.New(time.Second)
	if err != nil {
		t.Fatalf("docker.New: %v", err)
	}
	defer func() { _ = client.Close() }()
	err = client.Ping(context.Background())
	if !docker.DaemonUnreachable(err) {
		t.Fatalf("Ping without a daemon = %v, want an unreachable daemon", err)
	}
	return err
}

// runningLinkedDemo deploys linkedDemo over a fresh orchestrator and waits
// until it runs; the scenario is destroyed with the test.
func runningLinkedDemo(t *testing.T) (*Orchestrator, *recordingDeployer) {
	t.Helper()
	root := t.TempDir()
	writeScenario(t, root, "demo", linkedDemo)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	t.Cleanup(func() {
		dep.setDown(nil)
		_ = destroy(context.Background(), o)
	})
	waitOrchPhase(t, o, "running")
	return o, dep
}

// runningOperation is one operation on a running scenario that goes through
// the Docker daemon; prepare, when set, runs while the daemon still answers.
type runningOperation struct {
	name    string
	prepare func(ctx context.Context, o *Orchestrator) error
	call    func(ctx context.Context, o *Orchestrator) error
}

// runningOperations returns every Control operation on a running scenario
// that reaches the Docker daemon.
func runningOperations() []runningOperation {
	return []runningOperation{
		{name: "Pause", call: func(ctx context.Context, o *Orchestrator) error { return o.Pause(ctx, "demo") }},
		{
			name:    "Resume",
			prepare: func(ctx context.Context, o *Orchestrator) error { return o.Pause(ctx, "demo") },
			call:    func(ctx context.Context, o *Orchestrator) error { return o.Resume(ctx, "demo") },
		},
		{name: "RestartNode", call: func(ctx context.Context, o *Orchestrator) error { return o.RestartNode(ctx, "demo", "rtu") }},
		{name: "StopNode", call: func(ctx context.Context, o *Orchestrator) error { return o.StopNode(ctx, "demo", "rtu") }},
		{name: "RemoveNode", call: func(ctx context.Context, o *Orchestrator) error { return o.RemoveNode(ctx, "demo", "rtu") }},
		{name: "ConditionLink", call: func(ctx context.Context, o *Orchestrator) error {
			return o.ConditionLink(ctx, "demo", "rtu", "eth1", schema.Conditioning{}, schema.Conditioning{})
		}},
		{name: "Snapshot", call: func(ctx context.Context, o *Orchestrator) error { return o.Snapshot(ctx, "demo", "rtu", "s1") }},
		{name: "RestoreSnapshot", call: func(ctx context.Context, o *Orchestrator) error {
			return o.RestoreSnapshot(ctx, "demo", "rtu", "s1")
		}},
		{name: "ListSnapshots", call: func(ctx context.Context, o *Orchestrator) error {
			_, err := o.ListSnapshots(ctx, "demo", "rtu")
			return err
		}},
		{name: "Shell", call: func(ctx context.Context, o *Orchestrator) error {
			_, err := o.Shell(ctx, "demo", "rtu")
			return err
		}},
		{name: "Display", call: func(ctx context.Context, o *Orchestrator) error {
			_, err := o.Display(ctx, "demo", "rtu")
			return err
		}},
		{name: "Logs", call: func(ctx context.Context, o *Orchestrator) error {
			_, err := o.Logs(ctx, "demo", "rtu", false, 10)
			return err
		}},
		{name: "Metrics", call: func(ctx context.Context, o *Orchestrator) error {
			_, err := o.Metrics(ctx, "demo", "rtu")
			return err
		}},
		{name: "LinkDiagnostics", call: func(ctx context.Context, o *Orchestrator) error {
			_, err := o.LinkDiagnostics(ctx, "demo", "rtu", "eth1")
			return err
		}},
	}
}

// TestRunningOpsUnreachable checks every operation on a
// running scenario reports a daemon that went away as ErrDockerUnreachable
// over the SDK's error, and a failure of a daemon that answered as itself.
func TestRunningOpsUnreachable(t *testing.T) {
	unreachable := unreachableDaemonError(t)
	refused := errors.New("conflict: the daemon refused")
	for _, op := range runningOperations() {
		t.Run(op.name, func(t *testing.T) {
			for _, down := range []error{unreachable, refused} {
				o, dep := runningLinkedDemo(t)
				ctx := context.Background()
				if op.prepare != nil {
					if err := op.prepare(ctx, o); err != nil {
						t.Fatalf("prepare: %v", err)
					}
				}
				dep.setDown(down)
				err := op.call(ctx, o)
				if !errors.Is(err, down) {
					t.Fatalf("with the daemon failing with %v = %v, want that failure", down, err)
				}
				if got, want := errors.Is(err, ErrDockerUnreachable), docker.DaemonUnreachable(down); got != want {
					t.Errorf("with the daemon failing with %v: marked unreachable = %v, want %v (%v)", down, got, want, err)
				}
			}
		})
	}
}

// lastError returns the message of the last error event of stream, read
// until it closes, and the text of that event's "error" attribute.
func lastError(t *testing.T, stream <-chan Event) (message, attr string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-stream:
			if !ok {
				return message, attr
			}
			if e.Kind != EventError {
				continue
			}
			message, attr = e.Message, ""
			for _, a := range e.Attrs {
				if a.Key == "error" {
					attr = a.Value
				}
			}
		case <-deadline:
			t.Fatal("the stream never closed")
		}
	}
}

// TestDeployEndsWithAnUnreachableDaemon checks a deploy the daemon's absence
// fails ends its Progress with ErrDockerUnreachable, and that its error
// event and the reason List keeps name Docker first; a deploy a daemon that
// answered fails ends with no error beyond its event.
func TestDeployEndsWithAnUnreachableDaemon(t *testing.T) {
	unreachable := unreachableDaemonError(t)
	plain := ErrDockerUnreachable.Error() + ": "
	for _, down := range []error{unreachable, errors.New("pull access denied")} {
		root := t.TempDir()
		writeScenario(t, root, "demo", linkedDemo)
		dep := &recordingDeployer{down: down}
		o := newTestOrch(t, root, dep, &recordingLinker{})
		progress, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false)
		if err != nil {
			t.Fatalf("Deploy() = %v", err)
		}
		message, _ := lastError(t, progress.Events)
		waitNotRunning(t, o)
		_, failure := listed(t, o)
		want := docker.DaemonUnreachable(down)
		if got := errors.Is(progress.Err(), ErrDockerUnreachable); got != want {
			t.Errorf("failing with %v: Progress.Err() = %v, want unreachable %v", down, progress.Err(), want)
		}
		if !want && progress.Err() != nil {
			t.Errorf("failing with %v: Progress.Err() = %v, want nil", down, progress.Err())
		}
		if want && !errors.Is(progress.Err(), down) {
			t.Errorf("Progress.Err() = %v, want it over the SDK's error", progress.Err())
		}
		if got := strings.HasPrefix(message, plain); got != want {
			t.Errorf("failing with %v: error event %q, names Docker first = %v, want %v", down, message, got, want)
		}
		if got := strings.HasPrefix(failure, plain); got != want {
			t.Errorf("failing with %v: listed failure %q, names Docker first = %v, want %v", down, failure, got, want)
		}
	}
}

// TestDeployErrIgnoresALaterFailure checks the Progress of a deploy that
// came up stays without an error when the running scenario fails later.
func TestDeployErrIgnoresALaterFailure(t *testing.T) {
	unreachable := unreachableDaemonError(t)
	root := t.TempDir()
	writeScenario(t, root, "demo", linkedDemo)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	progress, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false)
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	drainUntilClosed(t, progress.Events)
	t.Cleanup(func() {
		dep.setDown(nil)
		_ = destroy(context.Background(), o)
	})
	dep.setDown(unreachable)
	if err := o.Pause(context.Background(), "demo"); !errors.Is(err, ErrDockerUnreachable) {
		t.Fatalf("Pause() = %v, want ErrDockerUnreachable", err)
	}
	if err := progress.Err(); err != nil {
		t.Fatalf("Progress.Err() after a later failure = %v, want nil", err)
	}
}

// TestBuildEndsWithAnUnreachableDaemon checks a build the daemon's absence
// fails ends its Progress with ErrDockerUnreachable and says so in its error
// event, and a build a daemon that answered fails does neither.
func TestBuildEndsWithAnUnreachableDaemon(t *testing.T) {
	unreachable := unreachableDaemonError(t)
	for _, down := range []error{unreachable, errors.New("build boom")} {
		root := t.TempDir()
		writeScenario(t, root, "demo", `
id: demo
signals:
  - id: s
nodes:
  - name: plc
    runtime: plant
    plant: {script: p.py, sensors: [s], actuators: [a], step: 10ms}
    image: {packages: {pip: [numpy]}}
`)
		o := newTestOrch(t, root, &recordingDeployer{down: down}, &recordingLinker{})
		progress, err := o.Build(context.Background(), "demo", revisionFor(o, "demo"))
		if err != nil {
			t.Fatalf("Build() = %v", err)
		}
		message, attr := lastError(t, progress.Events)
		if message != "build failed" {
			t.Fatalf("failing with %v: last error event = %q, want the build's failure", down, message)
		}
		want := docker.DaemonUnreachable(down)
		if got := errors.Is(progress.Err(), ErrDockerUnreachable); got != want {
			t.Errorf("failing with %v: Progress.Err() = %v, want unreachable %v", down, progress.Err(), want)
		}
		if !want && progress.Err() != nil {
			t.Errorf("failing with %v: Progress.Err() = %v, want nil", down, progress.Err())
		}
		if got := strings.HasPrefix(attr, ErrDockerUnreachable.Error()+": "); got != want {
			t.Errorf("failing with %v: error attribute %q, names Docker first = %v, want %v", down, attr, got, want)
		}
	}
}

// TestDestroyEndsWithAnUnreachableDaemon checks a teardown that cannot reach
// the daemon ends its Progress with ErrDockerUnreachable, and a teardown a
// daemon that answered fails, or a clean one, with none.
func TestDestroyEndsWithAnUnreachableDaemon(t *testing.T) {
	unreachable := unreachableDaemonError(t)
	for _, down := range []error{unreachable, errors.New("removal in progress"), nil} {
		o, dep := runningLinkedDemo(t)
		dep.setDown(down)
		progress, err := o.Destroy(context.Background(), "demo")
		if err != nil {
			t.Fatalf("Destroy() = %v", err)
		}
		drainUntilClosed(t, progress.Events)
		got := progress.Err()
		if down != nil && docker.DaemonUnreachable(down) {
			if !errors.Is(got, ErrDockerUnreachable) || !errors.Is(got, down) {
				t.Errorf("Progress.Err() = %v, want ErrDockerUnreachable over the SDK's error", got)
			}
			continue
		}
		if got != nil {
			t.Errorf("tearing down with the daemon failing with %v: Progress.Err() = %v, want nil", down, got)
		}
	}
}

// TestChecksAndCompilesMarkAnUnreachableDaemon checks CheckScenario's image
// lookup and an OpenPLC project's compile report a daemon that cannot be
// reached as ErrDockerUnreachable, and another failure as itself.
func TestChecksAndCompilesMarkAnUnreachableDaemon(t *testing.T) {
	unreachable := unreachableDaemonError(t)
	for _, down := range []error{unreachable, errors.New("no such image")} {
		root := t.TempDir()
		writeScenario(t, root, "demo", "id: demo\nsignals:\n  - id: s\nnodes:\n  - name: plc\n    runtime: plant\n    plant: {script: p.py, sensors: [s], actuators: [a], step: 10ms}\n")
		cfg := testOrchConfig(root)
		cfg.Deployment.RunnerContext = t.TempDir()
		dep := &recordingDeployer{down: down}
		o := New(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
		calls := map[string]func() error{
			"CheckScenario": func() error { _, err := o.CheckScenario(context.Background(), "demo"); return err },
			"CompileOpenPLCProject": func() error {
				_, err := o.CompileOpenPLCProject(context.Background(), []byte("project"))
				return err
			},
		}
		for name, call := range calls {
			err := call()
			if !errors.Is(err, down) {
				t.Fatalf("%s with the daemon failing with %v = %v, want that failure", name, down, err)
			}
			if got, want := errors.Is(err, ErrDockerUnreachable), docker.DaemonUnreachable(down); got != want {
				t.Errorf("%s with the daemon failing with %v: marked unreachable = %v, want %v", name, down, got, want)
			}
		}
	}
}

// TestProgressErr checks a Progress reports only a dependency failure, and
// none without an outcome.
func TestProgressErr(t *testing.T) {
	marked := errors.Join(ErrDockerUnreachable, errors.New("dial unix: no such file"))
	cases := []struct {
		name    string
		outcome func() error
		want    error
	}{
		{"no outcome", nil, nil},
		{"succeeded", func() error { return nil }, nil},
		{"another failure", func() error { return errors.New("exit status 1") }, nil},
		{"unreachable daemon", func() error { return marked }, marked},
	}
	for _, c := range cases {
		if got := NewProgress(nil, c.outcome).Err(); !errors.Is(got, c.want) || (c.want == nil && got != nil) {
			t.Errorf("%s: Err() = %v, want %v", c.name, got, c.want)
		}
	}
}
