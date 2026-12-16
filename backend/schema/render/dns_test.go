package render

import "testing"

// TestDNSScript checks dnsmasq runs authoritative-only and logging queries,
// with one quoted host record per name, in name order.
func TestDNSScript(t *testing.T) {
	const head = "set -e\n" +
		"exec dnsmasq \\\n  --keep-in-foreground \\\n  --log-facility=- \\\n  --log-queries \\\n" +
		"  --no-resolv \\\n  --no-hosts \\\n  --pid-file= \\\n  --address=/#/"
	cases := []struct {
		name      string
		addresses map[string]string
		want      string
	}{
		{"empty zone answers nothing", nil, head + "\n"},
		{"records in name order", map[string]string{"scada.plant.local": "10.0.3.2", "github.com": "10.0.5.2"},
			head + " \\\n  '--host-record=github.com,10.0.5.2' \\\n  '--host-record=scada.plant.local,10.0.3.2'\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DNSScript(tc.addresses); got != tc.want {
				t.Fatalf("DNSScript() =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
