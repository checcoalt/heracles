package schema

import (
	"math"
	"strings"
	"testing"
	"time"
)

// conditioned is a valid conditioning setting every field, for the tests to
// mutate.
func conditioned() Conditioning {
	return Conditioning{
		Delay:          10 * time.Millisecond,
		Jitter:         2 * time.Millisecond,
		LossPercent:    1.5,
		CorruptPercent: 0.1,
		RateBitsPerSec: 1_000_000,
	}
}

// TestConditioningValidateAccepts checks a conditioned direction, one at the
// bounds and an unconditioned one all pass.
func TestConditioningValidateAccepts(t *testing.T) {
	cases := map[string]Conditioning{
		"every field": conditioned(),
		"zero":        {},
		"bounds":      {Delay: MaxConditioningDuration, Jitter: MaxConditioningDuration, LossPercent: 100, CorruptPercent: 100, RateBitsPerSec: 8},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if err := c.Validate(); err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

// TestConditioningValidateRejects checks each value netem could not take, or
// would misread, is rejected with a message naming the field.
func TestConditioningValidateRejects(t *testing.T) {
	cases := map[string]func(*Conditioning){
		"negative delay":    func(c *Conditioning) { c.Delay = -time.Millisecond },
		"delay overflow":    func(c *Conditioning) { c.Delay = MaxConditioningDuration + time.Microsecond },
		"negative jitter":   func(c *Conditioning) { c.Jitter = -time.Millisecond },
		"jitter overflow":   func(c *Conditioning) { c.Jitter = MaxConditioningDuration + time.Microsecond },
		"jitter no delay":   func(c *Conditioning) { c.Delay = 0 },
		"negative loss":     func(c *Conditioning) { c.LossPercent = -1 },
		"loss over 100":     func(c *Conditioning) { c.LossPercent = 100.1 },
		"loss NaN":          func(c *Conditioning) { c.LossPercent = math.NaN() },
		"negative corrupt":  func(c *Conditioning) { c.CorruptPercent = -1 },
		"corrupt over 100":  func(c *Conditioning) { c.CorruptPercent = 101 },
		"corrupt NaN":       func(c *Conditioning) { c.CorruptPercent = math.NaN() },
		"rate below a byte": func(c *Conditioning) { c.RateBitsPerSec = 7 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := conditioned()
			mutate(&c)
			field, _, _ := strings.Cut(strings.TrimPrefix(name, "negative "), " ")
			if err := c.Validate(); err == nil || !strings.HasPrefix(err.Error(), field) {
				t.Fatalf("Validate() = %v, want an error naming the %s", err, field)
			}
		})
	}
}

// TestConditioningIsZero checks any set field makes a direction conditioned.
func TestConditioningIsZero(t *testing.T) {
	cases := map[string]struct {
		c    Conditioning
		want bool
	}{
		"zero":    {Conditioning{}, true},
		"delay":   {Conditioning{Delay: time.Millisecond}, false},
		"jitter":  {Conditioning{Jitter: time.Millisecond}, false},
		"loss":    {Conditioning{LossPercent: 1}, false},
		"corrupt": {Conditioning{CorruptPercent: 1}, false},
		"rate":    {Conditioning{RateBitsPerSec: 8}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.c.IsZero(); got != tc.want {
				t.Fatalf("IsZero() = %v, want %v", got, tc.want)
			}
		})
	}
}
