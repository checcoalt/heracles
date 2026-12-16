package docker

import (
	"net/netip"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

// TestStopSeconds checks the grace-period conversion into the daemon's
// whole-second unit: exact seconds pass through, fractions round up.
func TestStopSeconds(t *testing.T) {
	cases := map[time.Duration]int{
		5 * time.Second:         5,
		500 * time.Millisecond:  1,
		1100 * time.Millisecond: 2,
	}
	for d, want := range cases {
		if got := stopSeconds(d); got != want {
			t.Errorf("stopSeconds(%v) = %d, want %d", d, got, want)
		}
	}
}

// TestNetnsPath checks a PID maps to its host network-namespace path.
func TestNetnsPath(t *testing.T) {
	if got := netnsPath(1234); got != "/proc/1234/ns/net" {
		t.Errorf("netnsPath(1234) = %q, want /proc/1234/ns/net", got)
	}
}

// TestFirstIP checks the network-endpoint IP extraction: nil settings, no
// networks, and an endpoint with a valid address.
func TestFirstIP(t *testing.T) {
	if got := firstIP(nil); got != "" {
		t.Errorf("firstIP(nil) = %q, want empty", got)
	}
	if got := firstIP(&container.NetworkSettings{}); got != "" {
		t.Errorf("firstIP(no networks) = %q, want empty", got)
	}
	ns := &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{
		"bridge": {IPAddress: netip.MustParseAddr("172.17.0.2")},
	}}
	if got := firstIP(ns); got != "172.17.0.2" {
		t.Errorf("firstIP(bridge) = %q, want 172.17.0.2", got)
	}
}
