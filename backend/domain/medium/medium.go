// Package medium holds what the domain/medium/* Managers share: the Claims on the
// host's resources, the Ledger a Manager records what it acquired on, the bind
// mounts one declares, and the radio conversions of the wifi and hardware media.
package medium

// Fault is what kept a medium from reaching some nodes, which its error names.
type Fault struct {
	Nodes []string
	Err   error
}

// HardwareBridge names the bridge that joins, inside a hardware node, the lent port
// to the node's ends of its cables.
const HardwareBridge = "hwbr0"
