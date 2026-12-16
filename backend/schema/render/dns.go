package render

import (
	"maps"
	"slices"
	"strings"
)

// DNSScript renders the script a dns node runs: dnsmasq in the foreground,
// authoritative only (no upstream, no /etc/hosts), logging every query, with
// one host record per entry of addresses (name -> resolved IPv4 address) in
// name order. No PID file, which would need CHOWN.
func DNSScript(addresses map[string]string) string {
	args := []string{
		"exec dnsmasq", "--keep-in-foreground", "--log-facility=-", "--log-queries",
		"--no-resolv", "--no-hosts", "--pid-file=", "--address=/#/",
	}
	for _, name := range slices.Sorted(maps.Keys(addresses)) {
		args = append(args, shQuote("--host-record="+name+","+addresses[name]))
	}
	return "set -e\n" + strings.Join(args, " \\\n  ") + "\n"
}
