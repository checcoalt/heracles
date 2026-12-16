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
	if err := b.IsolateBridgePorts(ctx, "not-a-subnet"); err == nil || !strings.Contains(err.Error(), "not-a-subnet") {
		t.Errorf("IsolateBridgePorts = %v, want the client's parse error", err)
	}
	if _, err := b.HostVeth(ctx, "/nonexistent/netns", netip.MustParseAddr("10.0.0.2")); err == nil || !strings.Contains(err.Error(), "10.0.0.2") {
		t.Errorf("HostVeth = %v, want the client's error", err)
	}
}
