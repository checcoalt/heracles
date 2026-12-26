package config

import (
	"cmp"
	"fmt"
	"math"
	"time"

	"heracles/backend/schema"
)

// Signal holds the bounds of the analog signal medium.
type Signal struct {
	// MaxConnections caps the connections the bus socket serves at once.
	MaxConnections int `toml:"max_connections"`
	// ExchangeTimeout bounds one node's request and reply on the bus socket.
	ExchangeTimeout time.Duration `toml:"exchange_timeout"`
	// StartMargin is how long after the last simulated node is ready their
	// common first step falls.
	StartMargin time.Duration `toml:"start_margin"`
	// StartTimeout bounds the wait for the simulated nodes to be ready;
	// past it the start goes on without the late ones.
	StartTimeout time.Duration `toml:"start_timeout"`
}

// validate checks every bound is positive.
func (s Signal) validate() error {
	return cmp.Or(
		positive("signal.max_connections", s.MaxConnections),
		wholeMilliseconds("signal.exchange_timeout", s.ExchangeTimeout),
		positive("signal.start_margin", s.StartMargin),
		positive("signal.start_timeout", s.StartTimeout),
	)
}

// CAN holds the CAN bus medium's host-side defaults.
type CAN struct {
	// DefaultBitrate is the bit rate, in bit/s, of a bus authored without
	// one; at most schema.MaxCANBitrate.
	DefaultBitrate int `toml:"default_bitrate"`
	// TxQueueFrames is how many frames each bus member may have waiting to
	// transmit; a frame past a full queue is dropped.
	TxQueueFrames int `toml:"tx_queue_frames"`
	// Restart is how long a bus-off controller waits before it restarts,
	// like SocketCAN's restart-ms.
	Restart time.Duration `toml:"restart"`
}

// validate checks the default bitrate is one a bus may run at, and the
// transmit queue and restart delay are positive.
func (c CAN) validate() error {
	if c.DefaultBitrate <= 0 || c.DefaultBitrate > schema.MaxCANBitrate {
		return fmt.Errorf("config: can.default_bitrate must be between 1 and %d", schema.MaxCANBitrate)
	}
	return cmp.Or(
		positive("can.tx_queue_frames", c.TxQueueFrames),
		positive("can.restart", c.Restart),
	)
}

// Ethernet holds the wired link medium's host-side settings.
type Ethernet struct {
	// NetemLimit is how many frames a conditioned direction's netem qdisc
	// may hold; a frame past it is dropped.
	NetemLimit int64 `toml:"netem_limit"`
}

// validate checks the netem limit is positive and fits netem's 32-bit field.
func (e Ethernet) validate() error {
	if e.NetemLimit <= 0 || e.NetemLimit > math.MaxUint32 {
		return fmt.Errorf("config: ethernet.netem_limit must be between 1 and %d", uint32(math.MaxUint32))
	}
	return nil
}

// Wireless holds settings for a scenario's wireless (mac80211_hwsim) links.
type Wireless struct {
	// WorkDir is where the hostapd and wpa_supplicant daemons' working files
	// are written, one subdirectory per radio.
	WorkDir string `toml:"work_dir"`
	// DaemonStopTimeout is the grace a wireless daemon gets on SIGTERM
	// before the kill.
	DaemonStopTimeout time.Duration `toml:"daemon_stop_timeout"`
	// DaemonStartGrace is how long a started daemon must stay alive to count
	// as started.
	DaemonStartGrace time.Duration `toml:"daemon_start_grace"`
	// DaemonLogTailBytes bounds the daemon log quoted when it fails to start.
	DaemonLogTailBytes int `toml:"daemon_log_tail_bytes"`
	// RadioRenameTimeout bounds the wait for a moved radio's interface to
	// appear in its new network namespace.
	RadioRenameTimeout time.Duration `toml:"radio_rename_timeout"`
	// RadioRenamePollInterval is how often that interface is looked for
	// within RadioRenameTimeout.
	RadioRenamePollInterval time.Duration `toml:"radio_rename_poll_interval"`
}

// validate checks the work directory is named and every daemon timing is
// positive.
func (w Wireless) validate() error {
	return cmp.Or(
		required("wireless.work_dir", w.WorkDir),
		positive("wireless.daemon_stop_timeout", w.DaemonStopTimeout),
		positive("wireless.radio_rename_timeout", w.RadioRenameTimeout),
		positive("wireless.radio_rename_poll_interval", w.RadioRenamePollInterval),
		positive("wireless.daemon_start_grace", w.DaemonStartGrace),
		positive("wireless.daemon_log_tail_bytes", w.DaemonLogTailBytes),
	)
}
