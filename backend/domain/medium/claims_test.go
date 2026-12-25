package medium

import (
	"slices"
	"testing"
)

// TestClaims takes and releases resources across scenarios: an exclusive claim
// excludes every other scenario, shared ones coexist, a refused Take holds
// nothing, and a scenario never conflicts with itself.
func TestClaims(t *testing.T) {
	whole := []Claim{{Resource: "port enp3s0", Exclusive: true}}
	shared := []Claim{{Resource: "port enp3s0"}}
	both := []Claim{{Resource: "radio phy1", Exclusive: true}, {Resource: "port enp3s0"}}
	type step struct {
		who     string
		take    []Claim // nil releases
		refused bool
	}
	cases := map[string][]step{
		"exclusive until released":           {{who: "a", take: whole}, {who: "b", take: whole, refused: true}, {who: "a"}, {who: "b", take: whole}},
		"shared refused on an exclusive one": {{who: "a", take: whole}, {who: "b", take: shared, refused: true}},
		"exclusive refused on a shared one":  {{who: "a", take: shared}, {who: "b", take: whole, refused: true}},
		"shared until the last holder":       {{who: "a", take: shared}, {who: "b", take: shared}, {who: "a"}, {who: "c", take: whole, refused: true}, {who: "b"}, {who: "c", take: whole}},
		"a refused take holds nothing":       {{who: "a", take: whole}, {who: "b", take: both, refused: true}, {who: "c", take: both[:1]}},
		"a scenario takes again":             {{who: "a", take: whole}, {who: "a", take: whole}},
		"release by a non-holder":            {{who: "a", take: whole}, {who: "b"}, {who: "c", take: whole, refused: true}},
	}
	for name, steps := range cases {
		t.Run(name, func(t *testing.T) {
			var c Claims
			for i, s := range steps {
				if s.take == nil {
					c.Release(s.who)
					continue
				}
				if conflicts := c.Take(s.who, s.take); (conflicts != nil) != s.refused {
					t.Fatalf("step %d: %s Take = %+v, want refused %v", i, s.who, conflicts, s.refused)
				}
			}
		})
	}
}

// TestClaimsConflicts checks each claim another scenario's hold excludes comes
// with that scenario, and neither the asking scenario's own hold nor a shared one
// does, and that asking holds nothing.
func TestClaimsConflicts(t *testing.T) {
	var c Claims
	whole, shared := Claim{Node: "gw", Resource: "port enp3s0", Exclusive: true}, Claim{Node: "gw", Resource: "port enp4s0"}
	c.Take("a", []Claim{whole, shared})
	free := Claim{Resource: "radio phy1", Exclusive: true}
	if got, want := c.Conflicts("b", []Claim{shared, free, whole}), []Conflict{{whole, "a"}}; !slices.Equal(got, want) {
		t.Errorf("Conflicts = %+v, want %+v", got, want)
	}
	if !c.Held(shared.Resource) || c.Held(free.Resource) {
		t.Errorf("Held = %v for a shared port and %v for a free radio, want true and false", c.Held(shared.Resource), c.Held(free.Resource))
	}
	if got := c.Conflicts("a", []Claim{whole}); got != nil {
		t.Errorf("Conflicts of the holder = %+v, want none", got)
	}
	if got := c.Take("c", []Claim{free}); got != nil {
		t.Errorf("Take after a question = %+v, want the resource free", got)
	}
}
