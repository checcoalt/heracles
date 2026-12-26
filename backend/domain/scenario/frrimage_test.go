package scenario

import (
	"strings"
	"testing"
)

// TestNetworkNodeImageForFRR checks a node running FRR must build on the FRR
// image, while one that does not may bring its own image or use the FRR one.
func TestNetworkNodeImageForFRR(t *testing.T) {
	const routes = `
    network_device:
      mode: router
      routes: [{destination: 10.0.9.0/24, via: 10.0.1.2}]`
	const routing = `
    network_device:
      mode: router
      routing: {ospf: {interfaces: [{iface: eth1, area: 0}]}}`
	const router = `
    network_device: {mode: router}`
	cases := []struct {
		name, image, device string
		wantErr             string
	}{
		{"routes on the FRR image", `{packages: {apt: [iproute2]}}`, routes, ""},
		{"routes on a base of their own", `{packages: {base: debian:12-slim, apt: [iproute2]}}`, routes, "image.packages without a base"},
		{"routes on a ref", `{ref: debian:12-slim}`, routes, "image.packages without a base"},
		{"routes on a build", `{build: {dockerfile: "FROM debian:12-slim"}}`, routes, "image.packages without a base"},
		{"routing on the FRR image", `{packages: {apt: [iproute2]}}`, routing, ""},
		{"routing on a base of its own", `{packages: {base: debian:12-slim, apt: [iproute2]}}`, routing, "image.packages without a base"},
		{"plain router on a base of its own", `{packages: {base: debian:12-slim, apt: [iproute2]}}`, router, ""},
		{"plain router on the FRR image", `{packages: {apt: [iproute2]}}`, router, ""},
		{"plain router on a ref", `{ref: debian:12-slim}`, router, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			y := `
nodes:
  - name: r1
    runtime: network
    image: ` + tc.image + tc.device + "\n"
			_, err := Parse([]byte(y))
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Parse: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Parse err = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

// TestNetworkNodeWithoutImageRejected checks a network node still has to name
// an image source: the FRR base applies to a packages layer, not to no image.
func TestNetworkNodeWithoutImageRejected(t *testing.T) {
	y := `
nodes:
  - name: r1
    runtime: network
    network_device: {mode: router}
`
	if _, err := Parse([]byte(y)); err == nil || !strings.Contains(err.Error(), "requires an image") {
		t.Fatalf("Parse err = %v, want the missing-image error", err)
	}
}
