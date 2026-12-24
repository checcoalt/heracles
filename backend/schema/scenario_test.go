package schema

import (
	"reflect"
	"testing"
)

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
			if got := (&Scenario{Nodes: tc.nodes}).HasActor(); got != tc.want {
				t.Errorf("HasActor() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestScenarioTopologyCopiesEveryField checks every Topology field exists in
// Scenario with the same type and Topology copies it, so a field added to
// both is never dropped.
func TestScenarioTopologyCopiesEveryField(t *testing.T) {
	sc := &Scenario{
		ID:          "s",
		Types:       []NodeType{{ID: "box"}},
		Signals:     []Signal{{ID: "x"}},
		Nodes:       []Node{{Name: "n"}},
		Links:       []Link{{A: Endpoint{Node: "n", Iface: "eth1"}}},
		Buses:       []Bus{{Name: "can0"}},
		Layout:      map[string]NodeLayout{"n": {X: 1}},
		BusLayout:   map[string]BusLayout{"can0": {X: 2}},
		Annotations: []Annotation{{ID: "a"}},
	}
	tp := reflect.ValueOf(sc.Topology())
	scv := reflect.ValueOf(*sc)
	for i := range tp.NumField() {
		f := tp.Type().Field(i)
		sf, ok := scv.Type().FieldByName(f.Name)
		if !ok || sf.Type != f.Type {
			t.Errorf("Scenario has no field %s %v", f.Name, f.Type)
			continue
		}
		if tp.Field(i).IsZero() || !reflect.DeepEqual(tp.Field(i).Interface(), scv.FieldByName(f.Name).Interface()) {
			t.Errorf("Topology().%s = %v, want %v", f.Name, tp.Field(i), scv.FieldByName(f.Name))
		}
	}
}
