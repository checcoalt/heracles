package deployment

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"heracles/backend/adapters/netlink"
)

// TestHostBoundaryDelegatesToPorts checks the bridge operations reach the
// netlink client, whose own errors come back unchanged.
func TestHostBoundaryDelegatesToPorts(t *testing.T) {
	b := HostBoundary{Ports: netlink.New(0)}
	ctx := context.Background()
	if err := b.IsolatePort(ctx, "no-such-port"); err == nil || !strings.Contains(err.Error(), "no-such-port") {
		t.Errorf("IsolatePort = %v, want the client's error", err)
	}
	if _, err := b.HostVeth(ctx, "/nonexistent/netns", netip.MustParseAddr("10.0.0.2")); err == nil || !strings.Contains(err.Error(), "10.0.0.2") {
		t.Errorf("HostVeth = %v, want the client's error", err)
	}
}
