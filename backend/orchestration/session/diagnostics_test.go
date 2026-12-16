package session

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/schema"
)

// TestStatus checks a status carries the declared nodes and links and the
// phase, then, once deployed, each container's state, a node whose
// container is missing or cannot be inspected being gone.
func TestStatus(t *testing.T) {
	t.Run("before the deploy", func(t *testing.T) {
		sc := linkedScenario()
		s := newTestSession(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
		want := Status{ScenarioID: "demo", Phase: "starting",
			Nodes: []NodeStatus{{Name: "plc1", Image: "img"}, {Name: "sim1", Image: "img"}},
			Links: []LinkStatus{{A: "plc1", B: "sim1"}}}
		if got := s.Status(t.Context()); !reflect.DeepEqual(got, want) {
			t.Fatalf("Status = %+v, want %+v", got, want)
		}
	})
	t.Run("deployed", func(t *testing.T) {
		s, _ := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
		st := s.Status(t.Context())
		if st.Phase != "running" || st.Nodes[0].State != string(docker.StatusRunning) || st.Nodes[0].IP != "172.30.0.2" {
			t.Fatalf("Status = %+v, want running nodes with their address", st)
		}
	})
	t.Run("container not inspectable", func(t *testing.T) {
		dep := &recordingDeployer{}
		s, _ := deployedSession(t, dep, &recordingLinker{})
		dep.inspectErr = errors.New("no such container")
		if st := s.Status(t.Context()); st.Nodes[0].State != "gone" || st.Nodes[1].State != "gone" {
			t.Fatalf("Status nodes = %+v, want gone", st.Nodes)
		}
	})
	t.Run("node without a container", func(t *testing.T) {
		s, _ := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
		s.sc = &schema.Scenario{ID: "demo", Nodes: append(s.sc.Nodes, schema.Node{Name: "late"})}
		if st := s.Status(t.Context()); st.Nodes[2].State != "gone" {
			t.Fatalf("Status of a node without a container = %+v, want gone", st.Nodes[2])
		}
	})
}

// TestMetrics checks a node's container stats come back under its name, and
// that a stats failure and an unknown node are errors.
func TestMetrics(t *testing.T) {
	dep := &recordingDeployer{stats: docker.ContainerMetrics{CPUPercent: 12.5, MemBytes: 1 << 20, MemLimitBytes: 1 << 30, NetRxBytes: 7, NetTxBytes: 9, UptimeSeconds: 42}}
	s, _ := deployedSession(t, dep, &recordingLinker{})
	got, err := s.Metrics(t.Context(), "plc1")
	want := NodeMetrics{Node: "plc1", CPUPercent: 12.5, MemBytes: 1 << 20, MemLimitBytes: 1 << 30, NetRxBytes: 7, NetTxBytes: 9, UptimeSeconds: 42}
	if err != nil || got != want {
		t.Fatalf("Metrics = %+v, %v; want %+v", got, err, want)
	}
	if _, err := s.Metrics(t.Context(), "ghost"); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("Metrics of an unknown node = %v, want ErrNodeNotFound", err)
	}
	dep.statsErr = errors.New("stats boom")
	if _, err := s.Metrics(t.Context(), "plc1"); !errors.Is(err, dep.statsErr) {
		t.Fatalf("Metrics = %v, want the stats error", err)
	}
}

// TestLinkDiagnostics checks an interface's counters are read in its node's
// namespace, and that each lookup failure is an error.
func TestLinkDiagnostics(t *testing.T) {
	dep := &recordingDeployer{}
	lnk := &recordingLinker{stats: netlink.LinkStatistics{TxPackets: 1, RxPackets: 2, TxDropped: 3, RxDropped: 4}}
	s, _ := deployedSession(t, dep, lnk)
	s.linker = lnk
	got, err := s.LinkDiagnostics(t.Context(), "plc1", "eth1")
	if want := (LinkDiagnostics{TxPackets: 1, RxPackets: 2, TxDropped: 3, RxDropped: 4}); err != nil || got != want {
		t.Fatalf("LinkDiagnostics = %+v, %v; want %+v", got, err, want)
	}

	cases := []struct {
		name  string
		node  string
		fault func()
		want  error
	}{
		{"unknown node", "ghost", func() {}, ErrNodeNotFound},
		{"no namespace", "plc1", func() { dep.netnsErr = errors.New("netns boom") }, nil},
		{"counters unreadable", "plc1", func() { dep.netnsErr = nil; lnk.statsErr = errors.New("stats boom") }, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.fault()
			_, err := s.LinkDiagnostics(t.Context(), tc.node, "eth1")
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("LinkDiagnostics = %v, want an error (%v)", err, tc.want)
			}
		})
	}
}

// TestSignalDiagnostics checks a declared signal is read from the signal
// bus and an unknown one is ErrSignalNotFound.
func TestSignalDiagnostics(t *testing.T) {
	s := &Session{id: "demo", sigMgr: signalloop.Build(oneSignalScenario(), "", 1)}
	if got, err := s.SignalDiagnostics("s"); err != nil || got != (SignalDiagnostics{}) {
		t.Fatalf("SignalDiagnostics(s) = %+v, %v; want its initial value", got, err)
	}
	if _, err := s.SignalDiagnostics("ghost"); !errors.Is(err, ErrSignalNotFound) {
		t.Fatalf("SignalDiagnostics(ghost) = %v, want ErrSignalNotFound", err)
	}
}

// TestSummarize checks the listing entry counts every kind of element, ranks
// the runtimes and the node types most numerous first with ties by name,
// gives each type its first node's category, and carries the display
// metadata through.
func TestSummarize(t *testing.T) {
	sc := &schema.Scenario{
		ID:      "demo",
		Signals: []schema.Signal{{ID: "s1"}, {ID: "s2"}},
		Nodes: []schema.Node{
			{Name: "a", Type: "plant", Category: "field", Runtime: schema.RuntimePlant},
			{Name: "b", Type: "plant", Category: "tools", Runtime: schema.RuntimePlant},
			{Name: "c", Type: "linux", Category: "endpoints", Runtime: schema.RuntimeImage},
			{Name: "d", Type: "kali", Category: "attack", Runtime: schema.RuntimeImage},
			{Name: "e", Type: "plc", Category: "control", Runtime: schema.RuntimeController},
		},
		Links:       []schema.Link{{A: schema.Endpoint{Node: "a"}, B: schema.Endpoint{Node: "b"}}},
		Name:        "Demo",
		Description: "A demo scenario.",
		Icon:        "Gauge",
	}
	want := Summary{
		ID: "demo", NodeCount: 5, LinkCount: 1, SignalCount: 2,
		Name: "Demo", Description: "A demo scenario.", Icon: "Gauge",
		RuntimeCounts: []RuntimeCount{{Runtime: "image", Count: 2}, {Runtime: "plant", Count: 2}, {Runtime: "controller", Count: 1}},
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
	if got := Summarize("bare", &schema.Scenario{}); got.NodeCount != 0 || len(got.RuntimeCounts) != 0 || len(got.NodeTypes) != 0 {
		t.Fatalf("Summarize of an empty scenario = %+v", got)
	}
}

// TestStatusOfAStoppedSession checks a status after the session ended names
// its final phase.
func TestStatusOfAStoppedSession(t *testing.T) {
	s := newTestSession(oneSignalScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	stop := runSession(t, s)
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if st := s.Status(context.Background()); st.Phase != "stopped" {
		t.Fatalf("Status phase = %q, want stopped", st.Phase)
	}
}
