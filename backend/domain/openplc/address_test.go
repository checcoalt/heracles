package openplc

import (
	"strings"
	"testing"
)

// TestValidateAddressAccepts checks every size is accepted with its default
// type or a suffix it holds, in every area it exists in, and returns its area.
func TestValidateAddressAccepts(t *testing.T) {
	cases := []struct {
		name, text string
		want       Area
	}{
		{"input bit", "%IX0.1", 'I'},
		{"highest bit with BOOL suffix", "%QX3.7:BOOL", 'Q'},
		{"lowest memory bit", "%MX0.0", 'M'},
		{"input byte", "%IB2", 'I'},
		{"output byte with SINT suffix", "%QB0:SINT", 'Q'},
		{"memory word", "%MW4", 'M'},
		{"input word with UINT suffix", "%IW1:UINT", 'I'},
		{"input double word", "%ID0", 'I'},
		{"memory double word with DINT suffix", "%MD1:DINT", 'M'},
		{"output double word with DWORD suffix", "%QD2:DWORD", 'Q'},
		{"memory long word", "%ML0", 'M'},
		{"input long word with LINT suffix", "%IL5:LINT", 'I'},
		{"leading zeros in index and bit", "%IX007.07", 'I'},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ValidateAddress(c.text)
			if err != nil || got != c.want {
				t.Fatalf("ValidateAddress(%q) = %c, %v; want %c", c.text, got, err, c.want)
			}
		})
	}
}

// TestValidateAddressRefuses checks each malformed address is refused with
// the reason.
func TestValidateAddressRefuses(t *testing.T) {
	cases := []struct{ name, text, reason string }{
		{"empty", "", "not a located variable"},
		{"no percent sign", "ID0", "not a located variable"},
		{"unknown area", "%ZD0", "not a located variable"},
		{"missing size", "%I0", "not a located variable"},
		{"lower-case type", "%MD1:dint", "not a located variable"},
		{"trailing text", "%ID0 ", "not a located variable"},
		{"index overflow", "%ID99999999999999999999", "index out of range"},
		{"type of another size", "%MD1:BOOL", "not BOOL"},
		{"type on a bit", "%IX0.0:REAL", "not REAL"},
		{"memory byte", "%MB0", "no memory bytes"},
		{"memory byte with suffix", "%MB0:SINT", "no memory bytes"},
		{"bit on a word", "%IW0.1", "only a bit address"},
		{"bit without its bit", "%IX0", "needs a bit"},
		{"bit past 7", "%IX0.8", "needs a bit"},
		{"bit overflow", "%IX0.99999999999999999999", "needs a bit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ValidateAddress(c.text); err == nil || !strings.Contains(err.Error(), c.reason) {
				t.Fatalf("ValidateAddress(%q) = %v, want an error saying %q", c.text, err, c.reason)
			}
		})
	}
}
