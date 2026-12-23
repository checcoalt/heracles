// Package render turns validated schema values into the scripts and
// configuration files a network, proxy or dns node runs. It is pure: every
// function returns text and performs no I/O. Its inputs must have passed
// domain/scenario validation, which guarantees each interpolated value is a
// single well-formed token.
package render

import (
	"fmt"
	"strings"
)

// shQuote wraps s in POSIX single quotes so it is one shell argument whatever
// it contains.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// pollLoop wraps body in a background loop that runs it once a second, so
// its steps apply whenever the interfaces they need appear. Nil for no body.
func pollLoop(body []string) []string {
	if len(body) == 0 {
		return nil
	}
	lines := append([]string{"(while :; do"}, body...)
	return append(lines, "  sleep 1", "done) &")
}

// createWhenParentExists renders one poll-loop step creating interface name
// on top of parent: once parent exists and name does not, every step runs in
// order; if one fails, name is deleted so the next tick retries from scratch.
func createWhenParentExists(name, parent string, steps []string) []string {
	n, p := shQuote(name), shQuote(parent)
	lines := []string{fmt.Sprintf("  if [ ! -e /sys/class/net/%s ] && [ -e /sys/class/net/%s ]; then", n, p)}
	// Chain the steps with && and fall back to deleting name: under `set -e`
	// a bare failing command would end the whole loop.
	for i, s := range steps {
		sep := " &&"
		if i == len(steps)-1 {
			sep = " ||"
		}
		lines = append(lines, "    "+s+sep)
	}
	return append(lines,
		fmt.Sprintf("    ip link del %s 2>/dev/null || true", n),
		"  fi",
	)
}

// ifaceInstance renders the command printing what identifies one instance of
// the interface dev (a quoted shell word): its sysfs inode. The kernel never
// gives a recreated interface the inode of the old one, as it may its ifindex.
func ifaceInstance(dev string) string {
	return "stat -L -c %i /sys/class/net/" + dev + " 2>/dev/null"
}
