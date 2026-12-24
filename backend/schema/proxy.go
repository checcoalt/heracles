package schema

import "fmt"

// ProxyConfig is a proxy node's single upstream service: one real host
// outside the simulation, exposed on the node's own address at the same
// ports it serves on.
type ProxyConfig struct {
	// Upstream is the real service's hostname or IPv4 address.
	Upstream string `yaml:"upstream,omitempty"`
	// Ports are the TCP ports forwarded, each listened on and dialed alike.
	Ports []int `yaml:"ports,omitempty"`
}

// Egress returns the egress a proxy node is implicitly granted: Upstream on
// each forwarded port, and nothing else.
func (c *ProxyConfig) Egress() *Egress {
	allow := make([]string, len(c.Ports))
	for i, p := range c.Ports {
		allow[i] = fmt.Sprintf("%s:%d", c.Upstream, p)
	}
	return &Egress{Mode: EgressAllowlist, Allow: allow}
}
