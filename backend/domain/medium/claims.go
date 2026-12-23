package medium

import (
	"errors"
	"fmt"
	"sync"
)

// ErrHostBusy is returned by Claims.Take when another scenario holds a
// resource in a way that excludes the claim.
var ErrHostBusy = errors.New("host resource in use by another scenario")

// Claim is a scenario's use of one host resource. An exclusive one shares the
// resource with no other scenario.
type Claim struct {
	Resource  string
	Exclusive bool
}

// Claims is the process-wide record of the host resources each scenario holds:
// the simulated radios, real ports and real radios. It does not coordinate
// separate processes. The zero value is ready and safe for concurrent use.
type Claims struct {
	mu   sync.Mutex
	held map[string][]Claim // by scenario id
}

// Take records claims as everything scenario holds, all or none. It fails with
// ErrHostBusy when another scenario holds one of the resources and either side
// is exclusive.
func (c *Claims) Take(scenario string, claims []Claim) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for holder, held := range c.held {
		if holder == scenario {
			continue
		}
		for _, h := range held {
			for _, cl := range claims {
				if h.Resource == cl.Resource && (h.Exclusive || cl.Exclusive) {
					return fmt.Errorf("%w: scenario %q holds %s", ErrHostBusy, holder, cl.Resource)
				}
			}
		}
	}
	if c.held == nil {
		c.held = map[string][]Claim{}
	}
	c.held[scenario] = claims
	return nil
}

// Release forgets everything scenario holds; holding nothing is a no-op.
func (c *Claims) Release(scenario string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.held, scenario)
}
