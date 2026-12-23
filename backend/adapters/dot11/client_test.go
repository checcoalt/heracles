package dot11

import (
	"context"
	"os"
	"path/filepath"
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

// TestResetRemovesStaleWorkDirs removes the daemons' dirs a crash left, and
// nothing else in the work dir.
func TestResetRemovesStaleWorkDirs(t *testing.T) {
	c, dir := testClient(t)
	for _, name := range []string{workDirPrefix + "ap-wlan0-1", "other"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Reset(t.Context()); err != nil {
		t.Fatalf("Reset = %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "other" {
		t.Fatalf("work dir = %v, %v; want only the other dir", entries, err)
	}
}

// TestClientFailureLeavesNothing checks every method that refuses its input
// or cannot reach the namespace fails without leaving a work dir (with its
// secrets) behind.
func TestClientFailureLeavesNothing(t *testing.T) {
	validAP := HostapdConfig{SSID: "s", FrequencyMHz: 2412, Security: Security{Mode: SecurityWPA2PSK, Passphrase: "hunter22"}, MACAllowlist: []string{"02:00:00:00:00:01"}}
	cases := []struct {
		name string
		call func(context.Context, *Client) error
	}{
		{"access point with an empty ssid", func(ctx context.Context, c *Client) error {
			_, err := c.StartAP(ctx, "ap", "/proc/self/ns/net", "wlan0", HostapdConfig{FrequencyMHz: 2412, Security: Security{Mode: SecurityOpen}})
			return err
		}},
		{"access point in a missing namespace after writing its files", func(ctx context.Context, c *Client) error {
			_, err := c.StartAP(ctx, "ap", "/proc/self/ns/missing", "wlan0", validAP)
			return err
		}},
		{"access point on a node name that is a path", func(ctx context.Context, c *Client) error {
			_, err := c.StartAP(ctx, "../x", "/proc/self/ns/net", "wlan0", validAP)
			return err
		}},
		{"station without its enterprise block", func(ctx context.Context, c *Client) error {
			_, err := c.StartStation(ctx, "ap", "/proc/self/ns/net", "wlan0", StationConfig{SSID: "s", Security: Security{Mode: SecurityWPA2Enterprise}})
			return err
		}},
		{"station in a missing namespace after writing its files", func(ctx context.Context, c *Client) error {
			_, err := c.StartStation(ctx, "ap", "/proc/self/ns/missing", "wlan0", StationConfig{SSID: "s", Security: Security{Mode: SecurityOpen}})
			return err
		}},
		{"mesh on a frequency that is not a channel", func(ctx context.Context, c *Client) error {
			_, err := c.JoinMesh(ctx, "ap", "/proc/self/ns/net", "wlan0", MeshConfig{MeshID: "m", FrequencyMHz: 2400, Security: Security{Mode: SecurityOpen}})
			return err
		}},
		{"monitor on a frequency that is not a channel", func(ctx context.Context, c *Client) error {
			return c.SetMonitor(ctx, "/proc/self/ns/net", "wlan0", 2400)
		}},
		{"move into a namespace iw cannot address", func(ctx context.Context, c *Client) error {
			return c.PlaceRadio(ctx, Radio{Phy: "phy0"}, "/var/run/netns/x", "wlan0")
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
		})
	}
}
