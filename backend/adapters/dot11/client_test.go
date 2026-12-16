package dot11

import (
	"context"
	"os"
	"testing"
	"time"
)

// testClient is a Client over a temp work dir that never touches the host.
func testClient(t *testing.T) (*Client, string) {
	t.Helper()
	dir := t.TempDir()
	return NewClient(Options{
		WorkDir: dir, HwsimModule: "mac80211_hwsim", StopTimeout: time.Second,
		StartGrace: 50 * time.Millisecond, LogTailBytes: 256,
	}), dir
}

// TestStopDaemonUntrackedIsNoOp tolerates a radio with no daemon, as a
// monitor radio always is.
func TestStopDaemonUntrackedIsNoOp(t *testing.T) {
	c, _ := testClient(t)
	if err := c.StopDaemon(t.Context(), "sniffer", "wlan0"); err != nil {
		t.Fatalf("StopDaemon = %v, want nil", err)
	}
}

// TestClientFailureLeavesNothing checks every method that refuses its input
// or cannot reach the namespace fails without leaving a work dir (with its
// secrets) or a daemon reservation behind.
func TestClientFailureLeavesNothing(t *testing.T) {
	validAP := HostapdConfig{SSID: "s", FrequencyMHz: 2412, Security: Security{Mode: SecurityWPA2PSK, Passphrase: "hunter22"}, MACAllowlist: []string{"02:00:00:00:00:01"}}
	cases := []struct {
		name string
		call func(context.Context, *Client) error
	}{
		{"access point with an empty ssid", func(ctx context.Context, c *Client) error {
			return c.StartAP(ctx, "ap", "/proc/self/ns/net", "wlan0", HostapdConfig{FrequencyMHz: 2412, Security: Security{Mode: SecurityOpen}})
		}},
		{"access point in a missing namespace after writing its files", func(ctx context.Context, c *Client) error {
			return c.StartAP(ctx, "ap", "/proc/self/ns/missing", "wlan0", validAP)
		}},
		{"access point on a node name escaping the work dir", func(ctx context.Context, c *Client) error {
			return c.StartAP(ctx, "..", "/proc/self/ns/net", "wlan0", validAP)
		}},
		{"station without its enterprise block", func(ctx context.Context, c *Client) error {
			return c.StartStation(ctx, "ap", "/proc/self/ns/net", "wlan0", StationConfig{SSID: "s", Security: Security{Mode: SecurityWPA2Enterprise}})
		}},
		{"station in a missing namespace after writing its files", func(ctx context.Context, c *Client) error {
			return c.StartStation(ctx, "ap", "/proc/self/ns/missing", "wlan0", StationConfig{SSID: "s", Security: Security{Mode: SecurityOpen}})
		}},
		{"mesh on a frequency that is not a channel", func(ctx context.Context, c *Client) error {
			return c.JoinMesh(ctx, "ap", "/proc/self/ns/net", "wlan0", MeshConfig{MeshID: "m", FrequencyMHz: 2400, Security: Security{Mode: SecurityOpen}})
		}},
		{"monitor on a frequency that is not a channel", func(ctx context.Context, c *Client) error {
			return c.SetMonitor(ctx, "/proc/self/ns/net", "wlan0", 2400)
		}},
		{"move into a namespace iw cannot address", func(ctx context.Context, c *Client) error {
			return c.MovePhyToNetns(ctx, "phy0", "/var/run/netns/x")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, dir := testClient(t)
			if err := tc.call(t.Context(), c); err == nil {
				t.Fatal("call = nil error")
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("work dir = %v, %v; want empty", entries, err)
			}
			if err := c.daemons.reserve(daemonKey("ap", "wlan0")); err != nil {
				t.Fatalf("reservation left behind: %v", err)
			}
		})
	}
}
