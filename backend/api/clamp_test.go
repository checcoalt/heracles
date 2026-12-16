package api

import (
	"math"
	"testing"
)

// TestClampToInt64 checks identity in range and saturation above it.
func TestClampToInt64(t *testing.T) {
	if got := clampToInt64(1000); got != 1000 {
		t.Errorf("clampToInt64(1000) = %d", got)
	}
	if got := clampToInt64(math.MaxUint64); got != math.MaxInt64 {
		t.Errorf("clampToInt64(MaxUint64) = %d, want saturated", got)
	}
}

// TestClampInt32 checks identity in range and saturation at both bounds.
func TestClampInt32(t *testing.T) {
	cases := []struct {
		name string
		in   int
		want int32
	}{
		{"zero", 0, 0},
		{"typical positive", 42, 42},
		{"typical negative", -42, -42},
		{"exact max", math.MaxInt32, math.MaxInt32},
		{"exact min", math.MinInt32, math.MinInt32},
		{"overflow clamps to max", math.MaxInt32 + 1, math.MaxInt32},
		{"underflow clamps to min", math.MinInt32 - 1, math.MinInt32},
		{"large overflow clamps to max", math.MaxInt32 * 1000, math.MaxInt32},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := clampInt32(c.in); got != c.want {
				t.Errorf("clampInt32(%d) = %d, want %d", c.in, got, c.want)
			}
		})
	}
}
