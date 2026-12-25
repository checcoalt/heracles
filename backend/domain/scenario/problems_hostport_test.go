package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// published parses published port rules or fails the test.
func published(t *testing.T, rules ...string) []schema.PublishedPort {
	t.Helper()
	ports, err := schema.ParsePublishedPorts(rules)
	if err != nil {
		t.Fatalf("ParsePublishedPorts(%q): %v", rules, err)
	}
	return ports
}

// TestHostPortDuplicate reports a host port and protocol published twice,
// by two nodes or by one, on the later rule; tcp is the default protocol
// and another protocol or port is no duplicate.
func TestHostPortDuplicate(t *testing.T) {
	sc := &schema.Scenario{Topology: schema.Topology{
		Nodes: []schema.Node{
			{Name: "influx-a", PublishedPorts: published(t, "8086:8086/tcp", "53:53/udp")},
			{Name: "influx-b", PublishedPorts: published(t, "8086:9000", "53:53/tcp", "8087:8086")},
			{Name: "grafana", PublishedPorts: published(t, "3000:3000", "3000:3001/tcp")},
		},
	}}
	got := hostPortProblems(sc.Nodes)
	want := []problemKey{
		{CodeHostPortDuplicate, ProblemTarget{Kind: TargetNode, Name: "influx-b", Field: "8086/tcp"}, SectionContainer},
		{CodeHostPortDuplicate, ProblemTarget{Kind: TargetNode, Name: "grafana", Field: "3000/tcp"}, SectionContainer},
	}
	if !reflect.DeepEqual(keysOf(got), want) {
		t.Fatalf("problems = %+v, want %+v", keysOf(got), want)
	}
	if !strings.Contains(got[0].Message, `"influx-a"`) || !strings.Contains(got[1].Message, "twice") || got[0].Remedy == "" {
		t.Errorf("messages = %q, %q", got[0].Message, got[1].Message)
	}
	// DeployProblems runs the rule
	if keys := keysOf(DeployProblems(sc, nil)); !reflect.DeepEqual(keys, want) {
		t.Errorf("DeployProblems = %+v, want %+v", keys, want)
	}
}

// TestHostPortTakenProblem names the binding and its holder on the node's
// container section.
func TestHostPortTakenProblem(t *testing.T) {
	p := HostPortTakenProblem("influx", "127.0.0.1:8086/tcp", `scenario "plant", node "influx"`)
	want := problemKey{CodeHostPortTaken, ProblemTarget{Kind: TargetNode, Name: "influx", Field: "127.0.0.1:8086/tcp"}, SectionContainer}
	if keysOf([]Problem{p})[0] != want {
		t.Errorf("problem = %+v", p)
	}
	if !strings.Contains(p.Message, "127.0.0.1:8086/tcp") || !strings.Contains(p.Message, `scenario "plant"`) || p.Remedy == "" {
		t.Errorf("texts = %q / %q", p.Message, p.Remedy)
	}
}
