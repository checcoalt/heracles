package medium

import (
	"slices"
	"sync"
)

// Claim is the use a scenario makes of one host resource, for Node. An
// exclusive one shares the resource with no other scenario.
type Claim struct {
	Node      string
	Resource  string
	Exclusive bool
}

// Conflict is a claim and the scenario whose hold on the resource excludes it.
type Conflict struct {
	Claim
	Holder string
}

// Claims is the process-wide record of the host resources each scenario holds: the
// simulated radios, real ports and radios, devices and published ports. It does not coordinate
// separate processes. The zero value is ready and safe for concurrent use.
type Claims struct {
	mu   sync.Mutex
	held map[string][]Claim // by scenario id
}

// Take records claims as everything scenario holds, or, when other scenarios'
// holds exclude some, records nothing and returns those as Conflicts does.
func (c *Claims) Take(scenario string, claims []Claim) []Conflict {
	c.mu.Lock()
	defer c.mu.Unlock()
	if conflicts := c.conflicts(scenario, claims); len(conflicts) > 0 {
		return conflicts
	}
	if c.held == nil {
		c.held = map[string][]Claim{}
	}
	c.held[scenario] = claims
	return nil
}

// Conflicts returns each of claims another scenario's hold excludes: one on the
// same resource, either side being exclusive.
func (c *Claims) Conflicts(scenario string, claims []Claim) []Conflict {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conflicts(scenario, claims)
}

// Held reports whether any scenario holds resource.
func (c *Claims) Held(resource string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, held := range c.held {
		if slices.ContainsFunc(held, func(h Claim) bool { return h.Resource == resource }) {
			return true
		}
	}
	return false
}

// conflicts is Conflicts with c.mu held.
func (c *Claims) conflicts(scenario string, claims []Claim) []Conflict {
	var out []Conflict
	for _, claim := range claims {
		for holder, held := range c.held {
			if holder != scenario && slices.ContainsFunc(held, func(h Claim) bool {
				return h.Resource == claim.Resource && (h.Exclusive || claim.Exclusive)
			}) {
				out = append(out, Conflict{Claim: claim, Holder: holder})
				break
			}
		}
	}
	return out
}

// Release forgets everything scenario holds; holding nothing is a no-op.
func (c *Claims) Release(scenario string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.held, scenario)
}
