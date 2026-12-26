package session

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"

	cerrdefs "github.com/containerd/errdefs"
)

// statusOf is s's status, which must be readable.
func statusOf(t *testing.T, s *Session) Status {
	t.Helper()
	st, err := s.Status(t.Context())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	return st
}

// TestStatus checks a status carries the phase, the run and the declared nodes,
// then, once deployed, what each container is, a node whose container is missing
// being gone and one that cannot be inspected an error.
func TestStatus(t *testing.T) {
	t.Run("before the deploy", func(t *testing.T) {
		s := newTestSession(linkedScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
		want := Status{Phase: PhaseStarting, Nodes: []NodeStatus{{Name: "plc1"}, {Name: "sim1"}}}
		if got := statusOf(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("Status = %+v, want %+v", got, want)
		}
	})
	t.Run("deployed", func(t *testing.T) {
		s, mgr := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
		s.run = openTestRun(t, t.TempDir())
		id, _ := mgr.ContainerID("plc1")
		want := NodeStatus{Name: "plc1", Image: "image of " + id, State: string(docker.StatusRunning), Uptime: time.Minute, IP: "172.30.0.2"}
		if st := statusOf(t, s); st.Phase != PhaseRunning || st.RunID != s.run.ID || st.Nodes[0] != want {
			t.Fatalf("Status = %+v, want running in its run, with %+v", st, want)
		}
	})
	t.Run("container removed", func(t *testing.T) {
		dep := &recordingDeployer{}
		s, _ := deployedSession(t, dep, &recordingLinker{})
		dep.inspectErr = cerrdefs.ErrNotFound
		if st := statusOf(t, s); st.Nodes[0].State != "gone" || st.Nodes[1].State != "gone" {
			t.Fatalf("Status nodes = %+v, want gone", st.Nodes)
		}
	})
	t.Run("container not inspectable", func(t *testing.T) {
		dep := &recordingDeployer{}
		s, _ := deployedSession(t, dep, &recordingLinker{})
		dep.inspectErr = errors.New("the daemon does not answer")
		if _, err := s.Status(t.Context()); !errors.Is(err, dep.inspectErr) {
			t.Fatalf("Status = %v, want the daemon's failure", err)
		}
	})
	t.Run("node without a container", func(t *testing.T) {
		s, _ := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
		s.cfg.Scenario = &schema.Scenario{Topology: schema.Topology{Nodes: append(s.cfg.Scenario.Nodes, schema.Node{Name: "late"})}}
		if st := statusOf(t, s); st.Nodes[2].State != "gone" {
			t.Fatalf("Status of a node without a container = %+v, want gone", st.Nodes[2])
		}
	})
	t.Run("failed", func(t *testing.T) {
		s := newTestSession(exitScenario(), t.TempDir(), &recordingDeployer{deployErr: errors.New("deploy boom")}, &recordingLinker{})
		_ = runToEnd(t.Context(), s)
		if st := statusOf(t, s); st.Phase != PhaseFailed || !strings.Contains(st.Failure, "deploy boom") {
			t.Fatalf("Status = %+v, want failed with the reason", st)
		}
	})
}

// TestMetrics checks a node's container stats come back, and that a stats failure,
// a container that vanished and an unknown node are errors.
func TestMetrics(t *testing.T) {
	dep := &recordingDeployer{stats: docker.ContainerMetrics{CPUPercent: 12.5, MemBytes: 1 << 20, MemLimitBytes: 1 << 30}}
	s, _ := deployedSession(t, dep, &recordingLinker{})
	got, err := s.Metrics(t.Context(), "plc1")
	if err != nil || got != dep.stats {
		t.Fatalf("Metrics = %+v, %v; want %+v", got, err, dep.stats)
	}
	if _, err := s.Metrics(t.Context(), "ghost"); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("Metrics of an unknown node = %v, want ErrNodeNotFound", err)
	}
	dep.statsErr = errors.New("stats boom")
	if _, err := s.Metrics(t.Context(), "plc1"); !errors.Is(err, dep.statsErr) {
		t.Fatalf("Metrics = %v, want the stats error", err)
	}
	dep.statsErr = cerrdefs.ErrNotFound
	if _, err := s.Metrics(t.Context(), "plc1"); !errors.Is(err, ErrNodeNotRunning) {
		t.Fatalf("Metrics of a vanished container = %v, want ErrNodeNotRunning", err)
	}
}

// TestReadSignals checks the signals of the scenario are read from the signal bus once
// the nodes are deployed, all of them or those asked for, and an unknown one is
// ErrSignalNotFound.
func TestReadSignals(t *testing.T) {
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{{
		Name: "plc", Runtime: schema.RuntimeOpenPLC,
		OpenPLC: &schema.OpenPLCSource{IO: map[string]string{"s": "%QD0", "other": "%QD1"}, Outputs: []string{"s", "other"}},
	}}}}
	if _, err := newTestSession(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{}).ReadSignals(nil); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("ReadSignals before the deploy = %v, want ErrNotRunning", err)
	}
	s, _ := runningSession(t, sc, &recordingDeployer{}, &recordingLinker{})
	for name, tc := range map[string]struct {
		ids  []string
		want []string
	}{
		"all":   {nil, []string{"other", "s"}},
		"asked": {[]string{"s"}, []string{"s"}},
	} {
		got, err := s.ReadSignals(tc.ids)
		if err != nil || !slices.Equal(slices.Sorted(maps.Keys(got)), tc.want) {
			t.Fatalf("%s: ReadSignals(%v) = %+v, %v; want %v", name, tc.ids, got, err, tc.want)
		}
		if got["s"].Seq != 0 {
			t.Fatalf("%s: s = %+v, want it never written", name, got["s"])
		}
	}
	if _, err := s.ReadSignals([]string{"s", "ghost"}); !errors.Is(err, ErrSignalNotFound) || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("ReadSignals(s, ghost) = %v, want ErrSignalNotFound naming ghost", err)
	}
}

// TestSummarize checks the listing entry counts every kind of element, ranks
// the node types most numerous first with ties by name, gives each type its first node's category, and carries the display
// metadata through.
func TestSummarize(t *testing.T) {
	sc := &schema.Scenario{

		Topology: schema.Topology{
			Nodes: []schema.Node{
				{Name: "a", Type: "plant", Category: "field", Runtime: schema.RuntimePlant},
				{Name: "b", Type: "plant", Category: "tools", Runtime: schema.RuntimePlant},
				{Name: "c", Type: "linux", Category: "endpoints", Runtime: schema.RuntimeImage},
				{Name: "d", Type: "kali", Category: "attack", Runtime: schema.RuntimeImage},
				{Name: "e", Type: "plc", Category: "control", Runtime: schema.RuntimeController},
			},
			Links: []schema.Link{{A: schema.Endpoint{Node: "a"}, B: schema.Endpoint{Node: "b"}}},
		},
		Name:        "Demo",
		Description: "A demo scenario.",
		Icon:        "Gauge",
	}
	want := Summary{
		ID: "demo", LinkCount: 1,
		Name: "Demo", Description: "A demo scenario.", Icon: "Gauge",
		NodeTypes: []NodeTypeCount{
			{Type: "plant", Category: "field", Count: 2},
			{Type: "kali", Category: "attack", Count: 1},
			{Type: "linux", Category: "endpoints", Count: 1},
			{Type: "plc", Category: "control", Count: 1},
		},
	}
	if got := Summarize("demo", sc); !reflect.DeepEqual(got, want) {
		t.Fatalf("Summarize = %+v, want %+v", got, want)
	}
	if got := Summarize("bare", &schema.Scenario{}); len(got.NodeTypes) != 0 {
		t.Fatalf("Summarize of an empty scenario = %+v", got)
	}
}

// TestStatusOfAStoppedSession checks a status after the session ended names
// its final phase.
func TestStatusOfAStoppedSession(t *testing.T) {
	s := newTestSession(&schema.Scenario{}, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	stop := runSession(t, s)
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if st := statusOf(t, s); st.Phase != PhaseStopped {
		t.Fatalf("Status phase = %v, want stopped", st.Phase)
	}
}
