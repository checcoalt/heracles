package render

import (
	"testing"

	"heracles/backend/schema"
)

// TestProxyScript checks one socat listener per port, each dialing the given
// address rather than the upstream name, and a trailing wait.
func TestProxyScript(t *testing.T) {
	cases := []struct {
		name  string
		ports []int
		want  string
	}{
		{"no port only waits", nil, "set -e\nwait\n"},
		{"one listener per port", []int{443, 22}, "set -e\n" +
			"socat TCP-LISTEN:443,fork,reuseaddr TCP:192.0.2.4:443 &\n" +
			"socat TCP-LISTEN:22,fork,reuseaddr TCP:192.0.2.4:22 &\n" +
			"wait\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &schema.ProxyConfig{Upstream: "github.com", Ports: tc.ports}
			if got := ProxyScript(c, "192.0.2.4"); got != tc.want {
				t.Fatalf("ProxyScript() =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
