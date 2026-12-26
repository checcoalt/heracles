package config

import (
	"cmp"
	"fmt"
	"math"
	"time"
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
	// RadioRenameTimeout bounds the wait for a moved radio's interface to
	// appear in its new network namespace.
	RadioRenameTimeout time.Duration `toml:"radio_rename_timeout"`
}

// validate checks the work directory is named and the timeout positive.
func (w Wireless) validate() error {
	return cmp.Or(
		required("wireless.work_dir", w.WorkDir),
		positive("wireless.radio_rename_timeout", w.RadioRenameTimeout),
	)
}
