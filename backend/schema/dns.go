package schema

// DNSConfig is a dns node's zone: each name it answers for mapped to a
// target (an IPv4 address, a node terminating one link, or "node.iface")
// that the deployer resolves to the record's address. Every other name is
// NXDOMAIN, never forwarded.
type DNSConfig struct {
	Records map[string]string `yaml:"records,omitempty"`
}
