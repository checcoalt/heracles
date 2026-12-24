// Package medium is the contract every domain/medium/* Manager satisfies
// structurally: the optional Runner, Attacher and Teardowner roles, the bind
// mounts one declares, the Ledger a Manager records its host resources on, and the radio
// conversions the wifi and hardware media share.
package medium

import "context"

// Runner is a Manager with a front that runs for the scenario's whole
// lifetime. Run blocks until ctx is cancelled (nil) or the front fails on its
// own (an error).
type Runner interface {
	Run(ctx context.Context) error
}

// Attacher is a Manager that wires the scenario's nodes once they exist.
// Attach is called once, after the nodes are deployed and before the scenario
// runs, with every node's network namespace path; the Manager's own plan
// decides which nodes it uses. It reports each resource it wires to report;
// a nil report discards them. After a failure the caller calls Teardown, which
// releases what was wired before it.
type Attacher interface {
	Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) error
}

// Teardowner is a Manager holding host resources that outlive a cancelled
// context. Teardown releases them in reverse acquisition order, best-effort,
// and returns the first error.
type Teardowner interface {
	Teardown(ctx context.Context) error
}
