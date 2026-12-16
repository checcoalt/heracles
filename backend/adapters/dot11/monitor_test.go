package dot11

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// recordedOps returns radioOps that log each step as one string and fail
// the step named failAt (an empty failAt never fails).
func recordedOps(steps *[]string, failAt string) radioOps {
	step := func(s string) error {
		*steps = append(*steps, s)
		if s == failAt {
			return errors.New("boom")
		}
		return nil
	}
	return radioOps{
		iw: func(args ...string) error { return step("iw " + strings.Join(args, " ")) },
		setUp: func(up bool) error {
			if up {
				return step("up")
			}
			return step("down")
		},
	}
}

// TestTuneMonitorOrder checks the one order the kernel accepts: the type is
// set on a down interface, the channel only once it is up (a monitor channel
// on a wiphy with no running interface is refused with EBUSY).
func TestTuneMonitorOrder(t *testing.T) {
	var steps []string
	if err := tuneMonitor(recordedOps(&steps, ""), "wlan0", 2437); err != nil {
		t.Fatalf("tuneMonitor() = %v", err)
	}
	want := []string{"down", "iw dev wlan0 set monitor none", "up", "iw dev wlan0 set freq 2437"}
	if !slices.Equal(steps, want) {
		t.Fatalf("steps = %q, want %q", steps, want)
	}
}

// TestTuneMonitorStopsAtTheFailingStep checks a failing step is named in the
// error and nothing after it runs: a radio left half-configured is reported,
// never tuned on top.
func TestTuneMonitorStopsAtTheFailingStep(t *testing.T) {
	cases := []struct {
		failAt string
		want   string
		ran    int
	}{
		{"down", "bring wlan0 down for monitor mode", 1},
		{"iw dev wlan0 set monitor none", "set monitor mode", 2},
		{"up", "bring wlan0 up in monitor mode", 3},
		{"iw dev wlan0 set freq 2437", "tune monitor channel", 4},
	}
	for _, tc := range cases {
		t.Run(tc.failAt, func(t *testing.T) {
			var steps []string
			err := tuneMonitor(recordedOps(&steps, tc.failAt), "wlan0", 2437)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "boom") {
				t.Fatalf("tuneMonitor() = %v, want %q wrapping the cause", err, tc.want)
			}
			if len(steps) != tc.ran {
				t.Fatalf("steps = %q, want the sequence to stop after %d", steps, tc.ran)
			}
		})
	}
}

// TestTypeMeshPointOrder checks a mesh radio is retyped while down and left
// down: addressing raises it later, with its type already final.
func TestTypeMeshPointOrder(t *testing.T) {
	var steps []string
	if err := typeMeshPoint(recordedOps(&steps, ""), "wlan0"); err != nil {
		t.Fatalf("typeMeshPoint() = %v", err)
	}
	want := []string{"down", "iw dev wlan0 set type mp"}
	if !slices.Equal(steps, want) {
		t.Fatalf("steps = %q, want %q", steps, want)
	}
}

// TestTypeMeshPointStopsAtTheFailingStep checks a failing step is named in the
// error, wraps its cause, and nothing after it runs.
func TestTypeMeshPointStopsAtTheFailingStep(t *testing.T) {
	cases := []struct {
		failAt string
		want   string
		ran    int
	}{
		{"down", "bring wlan0 down for mesh point mode", 1},
		{"iw dev wlan0 set type mp", "set mesh point mode", 2},
	}
	for _, tc := range cases {
		t.Run(tc.failAt, func(t *testing.T) {
			var steps []string
			err := typeMeshPoint(recordedOps(&steps, tc.failAt), "wlan0")
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "boom") {
				t.Fatalf("typeMeshPoint() = %v, want %q wrapping the cause", err, tc.want)
			}
			if len(steps) != tc.ran {
				t.Fatalf("steps = %q, want the sequence to stop after %d", steps, tc.ran)
			}
		})
	}
}
