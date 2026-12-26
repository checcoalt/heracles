package logging

import (
	"math"
	"testing"
)

// TestFormatBytes renders bytes below 1 KiB as is and larger values in the
// largest binary unit, up to EiB.
func TestFormatBytes(t *testing.T) {
	for n, want := range map[uint64]string{
		0:              "0 B",
		1023:           "1023 B",
		1024:           "1.0 KiB",
		1536:           "1.5 KiB",
		1 << 30:        "1.0 GiB",
		math.MaxUint64: "16.0 EiB",
	} {
		if got := FormatBytes(n); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
