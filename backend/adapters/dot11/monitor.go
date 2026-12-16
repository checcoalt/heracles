package dot11

import (
	"fmt"
	"strconv"
)

// radioOps are the two primitives the interface-type sequences use, both
// acting inside the radio's network namespace.
type radioOps struct {
	// iw runs `iw <args...>`.
	iw func(args ...string) error
	// setUp brings the interface up (true) or down (false).
	setUp func(up bool) error
}

// tuneMonitor puts iface into monitor mode on freqMHz, an already validated
// channel, in the order the kernel accepts: down, type monitor, up, then the
// frequency, which a wiphy takes only once a monitor interface is running.
func tuneMonitor(ops radioOps, iface string, freqMHz float64) error {
	if err := ops.setUp(false); err != nil {
		return fmt.Errorf("bring %s down for monitor mode: %w", iface, err)
	}
	if err := ops.iw("dev", iface, "set", "monitor", "none"); err != nil {
		return fmt.Errorf("set monitor mode: %w", err)
	}
	if err := ops.setUp(true); err != nil {
		return fmt.Errorf("bring %s up in monitor mode: %w", iface, err)
	}
	if err := ops.iw("dev", iface, "set", "freq", strconv.Itoa(int(freqMHz))); err != nil {
		return fmt.Errorf("tune monitor channel: %w", err)
	}
	return nil
}

// typeMeshPoint brings iface down and makes it a mesh point, leaving it
// down, so wpa_supplicant later joins the mesh without cycling the link.
func typeMeshPoint(ops radioOps, iface string) error {
	if err := ops.setUp(false); err != nil {
		return fmt.Errorf("bring %s down for mesh point mode: %w", iface, err)
	}
	if err := ops.iw("dev", iface, "set", "type", "mp"); err != nil {
		return fmt.Errorf("set mesh point mode: %w", err)
	}
	return nil
}
