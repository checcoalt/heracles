package orchestration

import (
	"context"
	"errors"
	"testing"
)

// shutdownScenario is a one-node scenario for the shutdown tests.
const shutdownScenario = `
id: demo
signals:
  - id: s
nodes:
  - {name: n, image: img}
`

// TestDeployAfterShutdownIsRefused checks that once Shutdown has started
// no Deploy registers a scenario: it is refused with ErrShuttingDown and
// nothing is left running.
func TestDeployAfterShutdownIsRefused(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", shutdownScenario)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	if err := o.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown = %v", err)
	}
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("Deploy after Shutdown = %v, want ErrShuttingDown", err)
	}
	if o.IsRunning("demo") {
		t.Fatal("a scenario deployed after Shutdown is running")
	}
}

// TestShutdownAndDeployRace checks a Deploy racing Shutdown either is
// refused or is torn down by it: no scenario survives the shutdown.
func TestShutdownAndDeployRace(t *testing.T) {
	for range 50 {
		root := t.TempDir()
		writeScenario(t, root, "demo", shutdownScenario)
		o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
		rev := revisionFor(o, "demo")
		deployed := make(chan error, 1)
		go func() {
			_, err := o.Deploy(context.Background(), "demo", rev, false)
			deployed <- err
		}()
		if err := o.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown = %v", err)
		}
		err := <-deployed
		if err != nil && !errors.Is(err, ErrShuttingDown) {
			t.Fatalf("Deploy = %v, want success or ErrShuttingDown", err)
		}
		if o.IsRunning("demo") {
			t.Fatalf("a scenario registered during Shutdown survived it (Deploy = %v)", err)
		}
	}
}
