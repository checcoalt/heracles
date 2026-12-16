package render

import (
	"fmt"
	"strings"

	"heracles/backend/schema"
)

// ProxyScript renders the script a proxy node runs: one socat listener per
// port of c, each forwarding to upstreamIP, the address the deployer pinned
// for c.Upstream, never the name itself.
func ProxyScript(c *schema.ProxyConfig, upstreamIP string) string {
	lines := []string{"set -e"}
	for _, p := range c.Ports {
		lines = append(lines, fmt.Sprintf("socat TCP-LISTEN:%d,fork,reuseaddr TCP:%s:%d &", p, upstreamIP, p))
	}
	lines = append(lines, "wait")
	return strings.Join(lines, "\n") + "\n"
}
