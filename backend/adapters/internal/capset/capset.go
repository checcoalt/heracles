// Package capset reads the capabilities the adapters check before privileged work.
package capset

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// Process returns this process's effective and permitted capability masks, bit
// n for capability number n.
func Process() (effective, permitted uint64, err error) {
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&hdr, &data[0]); err != nil {
		return 0, 0, fmt.Errorf("read capabilities: %w", err)
	}
	return uint64(data[0].Effective) | uint64(data[1].Effective)<<32,
		uint64(data[0].Permitted) | uint64(data[1].Permitted)<<32, nil
}
