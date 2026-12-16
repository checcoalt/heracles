package schema

import (
	"reflect"
	"testing"
)

// TestProxyConfigEgress checks the derived egress allows the upstream on each
// forwarded port and nothing else.
func TestProxyConfigEgress(t *testing.T) {
	cases := map[string]struct {
		c         ProxyConfig
		wantAllow []string
	}{
		"one entry per port":     {ProxyConfig{Upstream: "example.org", Ports: []int{443, 22}}, []string{"example.org:443", "example.org:22"}},
		"ipv4 upstream":          {ProxyConfig{Upstream: "192.0.2.10", Ports: []int{502}}, []string{"192.0.2.10:502"}},
		"no ports allow nothing": {ProxyConfig{Upstream: "example.org"}, []string{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			want := &Egress{Mode: EgressAllowlist, Allow: tc.wantAllow}
			if got := tc.c.Egress(); !reflect.DeepEqual(got, want) {
				t.Errorf("Egress() = %+v, want %+v", got, want)
			}
		})
	}
}
