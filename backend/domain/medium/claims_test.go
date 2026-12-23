package medium

import (
	"errors"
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
				if err := c.Take(s.who, s.take); errors.Is(err, ErrHostBusy) != s.refused || (err != nil) != s.refused {
					t.Fatalf("step %d: %s Take = %v, want refused %v", i, s.who, err, s.refused)
				}
			}
		})
	}
}
