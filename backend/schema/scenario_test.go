package schema

import "testing"

// TestScenarioHasActor checks HasActor finds an actor node among others and
// reports none without one.
func TestScenarioHasActor(t *testing.T) {
	cases := map[string]struct {
		nodes []Node
		want  bool
	}{
		"actor among others": {[]Node{{Name: "plc"}, {Name: "attacker", Actor: true}}, true},
		"no actor":           {[]Node{{Name: "plc"}}, false},
		"no nodes":           {nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := (&Scenario{Topology: Topology{Nodes: tc.nodes}}).HasActor(); got != tc.want {
				t.Errorf("HasActor() = %v, want %v", got, tc.want)
			}
		})
	}
}
