package socketcan

import (
	"encoding/binary"
	"time"

	"golang.org/x/sys/unix"
)

// The fault-confinement constants are fixed by the CAN specification
// (ISO 11898-1), so they stay out of config.toml.
const (
	// errorWarningLimit is the counter value from which a controller reports
	// the warning state.
	errorWarningLimit = unix.CAN_ERROR_WARNING_THRESHOLD
	// errorPassiveLimit is the counter value from which a controller is
	// error-passive.
	errorPassiveLimit = unix.CAN_ERROR_PASSIVE_THRESHOLD
	// busOffLimit is the transmit error count from which a controller is
	// bus-off.
	busOffLimit = unix.CAN_BUS_OFF_THRESHOLD
	// errorPenalty is what a transmitter adds to its transmit error count
	// for every error flag it sends, and a receiver to its receive error
	// count when the first bit after its own error flag is dominant.
	errorPenalty = 8
	// receiveRecoveryCount is where a receive error count above
	// errorPassiveLimit lands after a successful reception; the
	// specification allows any value from 119 to 127.
	receiveRecoveryCount = 127
	// errorFlagBits is the length of an error flag: six dominant bits from
	// an error-active controller, six recessive ones from an error-passive one.
	errorFlagBits = 6
	// errorDelimiterBits is the recessive error delimiter after the flags.
	errorDelimiterBits = 8
	// intermissionBits is the recessive interframe space before the next
	// start of frame.
	intermissionBits = 3
	// suspendTransmissionBits is the extra recessive time an error-passive
	// controller waits after its own transmission before sending again.
	suspendTransmissionBits = 8
	// recoveryOccurrences is how many sequences of recoveryRecessiveBits
	// consecutive recessive bits a bus-off controller must see to rejoin.
	recoveryOccurrences = 128
	// recoveryRecessiveBits is the length of one such sequence; every
	// frame's trailer, and every error delimiter with its intermission,
	// is one.
	recoveryRecessiveBits = 11
)

// errState is a controller's fault-confinement state, ordered by severity.
type errState int

const (
	stateActive errState = iota
	stateWarning
	statePassive
	stateBusOff
)

// counterState is the state one error counter alone puts a controller in,
// short of bus-off.
func counterState(count int) errState {
	switch {
	case count >= errorPassiveLimit:
		return statePassive
	case count >= errorWarningLimit:
		return stateWarning
	default:
		return stateActive
	}
}

// controller is one member's fault-confinement state: whether it is on the bus,
// its error counters, which also tell bus-off, and when it may transmit again. The
// zero value is a member off the bus.
type controller struct {
	online   bool
	tec, rec int
	// reported is the state the member's application was last told.
	reported errState
	// eligibleAt is the earliest time the member may start a transmission:
	// after suspend transmission, or after its bus-off recovery.
	eligibleAt time.Time
	// restartAt is when a bus-off controller is restarted: from then on its
	// application may queue frames again and it counts recovery sequences.
	restartAt time.Time
	// recovered counts the recovery sequences seen since restartAt, up to
	// countedUntil.
	recovered    int
	countedUntil time.Time
}

// state is the controller's current fault-confinement state.
func (c *controller) state() errState {
	if c.busOff() {
		return stateBusOff
	}
	return max(counterState(c.tec), counterState(c.rec))
}

// busOff reports whether the controller is bus-off, which only a recovery ends.
func (c *controller) busOff() bool {
	return c.tec >= busOffLimit
}

// errorActive reports whether the controller signals errors with dominant
// (active) error flags.
func (c *controller) errorActive() bool {
	s := c.state()
	return s == stateActive || s == stateWarning
}

// transmitted applies a successful transmission.
func (c *controller) transmitted() {
	c.tec = max(c.tec-1, 0)
}

// received applies a successful reception.
func (c *controller) received() {
	if c.rec > errorPassiveLimit-1 {
		c.rec = receiveRecoveryCount
		return
	}
	c.rec = max(c.rec-1, 0)
}

// transmitError applies an error flag sent as transmitter, entering bus-off
// at busOffLimit.
func (c *controller) transmitError() {
	c.tec += errorPenalty
}

// stateFrame is the error frame a SocketCAN driver reports when the
// controller's state changes to the current one, carrying both counters:
// CAN_ERR_BUSOFF on bus-off, otherwise CAN_ERR_CRTL with the warning or
// passive bit of each counter that reached it (as can_change_state sets
// them), or CAN_ERR_CRTL_ACTIVE back in the active state.
func (c *controller) stateFrame() [FrameSize]byte {
	var data [8]byte
	s := c.state()
	switch s {
	case stateBusOff:
		return c.errorFrame(unix.CAN_ERR_BUSOFF, data)
	case stateActive:
		data[1] = unix.CAN_ERR_CRTL_ACTIVE
		return c.errorFrame(unix.CAN_ERR_CRTL, data)
	}
	// Warning or passive: flag each counter that put the controller there
	tx, rx := byte(unix.CAN_ERR_CRTL_TX_PASSIVE), byte(unix.CAN_ERR_CRTL_RX_PASSIVE)
	if s == stateWarning {
		tx, rx = unix.CAN_ERR_CRTL_TX_WARNING, unix.CAN_ERR_CRTL_RX_WARNING
	}
	if counterState(c.tec) == s {
		data[1] |= tx
	}
	if counterState(c.rec) == s {
		data[1] |= rx
	}
	return c.errorFrame(unix.CAN_ERR_CRTL, data)
}

// restartFrame is the error frame a SocketCAN driver reports when it
// restarts a controller after bus-off.
func (c *controller) restartFrame() [FrameSize]byte {
	return c.errorFrame(unix.CAN_ERR_RESTARTED, [8]byte{})
}

// busErrorFrame is the error frame a SocketCAN driver with bus-error
// reporting would raise for one protocol error: the error type (data[2]),
// its location (data[3]), and CAN_ERR_ACK for one in the ACK slot, a missing
// acknowledgement.
func (c *controller) busErrorFrame(kind, location byte) [FrameSize]byte {
	id := uint32(unix.CAN_ERR_PROT | unix.CAN_ERR_BUSERROR)
	if location == unix.CAN_ERR_PROT_LOC_ACK {
		id |= unix.CAN_ERR_ACK
	}
	var data [8]byte
	data[2], data[3] = kind, location
	return c.errorFrame(id, data)
}

// errorFrame builds a struct can_frame with CAN_ERR_FLAG and class id,
// payload data, and the error counters in data[6] and data[7] as
// CAN_ERR_CNT announces them, each capped at a byte.
func (c *controller) errorFrame(id uint32, data [8]byte) [FrameSize]byte {
	var f [FrameSize]byte
	binary.NativeEndian.PutUint32(f[0:4], unix.CAN_ERR_FLAG|unix.CAN_ERR_CNT|id)
	f[4] = unix.CAN_ERR_DLC
	data[6], data[7] = byte(min(c.tec, 255)), byte(min(c.rec, 255)) //nolint:gosec // G115: clamped to 255 by min
	copy(f[8:], data[:])
	return f
}
