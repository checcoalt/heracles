//go:build e2e

package e2e

import (
	"testing"

	"heracles/e2e/harness"
)

// TestDisplayRefusals checks the display of a node that is not a vm, and of an
// unknown one, answers with an error, not a hang.
func TestDisplayRefusals(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-display-refusals"
	createAndDeploy(t, srv, id)
	requireSocketRefusal(t, "not a vm", dialNodeSocket(t, srv.DisplayURL(id, boxNode)))
	requireSocketRefusal(t, "unknown node", dialNodeSocket(t, srv.DisplayURL(id, "no-such-node")))
}
