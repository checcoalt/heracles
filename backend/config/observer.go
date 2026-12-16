package config

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"
)

// Observer holds the settings of the experiment observer, the host-side
// collectors that record a run.
type Observer struct {
	// ChunkBytes is the size at which every append-only stream of a run is
	// split into numbered files.
	ChunkBytes int64 `toml:"chunk_bytes"`
	// MaxRunBytes caps what one run writes in total; past it the run is
	// marked truncated.
	MaxRunBytes int64 `toml:"max_run_bytes"`
	// SignalSampleInterval is how often signal values are recorded.
	SignalSampleInterval time.Duration `toml:"signal_sample_interval"`
	// ActorWorkspace is the directory inside every actor node copied into
	// the run at teardown; empty copies none.
	ActorWorkspace string `toml:"actor_workspace"`
	// MediaQueueRecords is how many CAN records may wait to be written;
	// past it a record is dropped and counted.
	MediaQueueRecords int `toml:"media_queue_records"`
	// ModelProxy configures the proxy that records actors' model calls.
	ModelProxy ModelProxy `toml:"model_proxy"`
}

// validate checks the run limits, the actor workspace and the model proxy.
func (o Observer) validate() error {
	if err := positive("observer.chunk_bytes", o.ChunkBytes); err != nil {
		return err
	}
	if o.MaxRunBytes < o.ChunkBytes {
		return errors.New("config: observer.max_run_bytes must be at least observer.chunk_bytes")
	}
	if err := cmp.Or(
		positive("observer.signal_sample_interval", o.SignalSampleInterval),
		positive("observer.media_queue_records", o.MediaQueueRecords),
	); err != nil {
		return err
	}
	if w := o.ActorWorkspace; w != "" && (!path.IsAbs(w) || path.Clean(w) != w || w == "/") {
		return errors.New("config: observer.actor_workspace must be a clean absolute directory, or empty")
	}
	return o.ModelProxy.validate()
}

// ModelProxy configures the OpenAI-compatible reverse proxy actor nodes
// call instead of a model provider.
type ModelProxy struct {
	// Enabled starts the proxy listener; when false the rest is not validated.
	Enabled bool `toml:"enabled"`
	// Listen is the proxy's "host:port", with a wildcard host so every
	// scenario gateway reaches it.
	Listen string `toml:"listen"`
	// ReadHeaderTimeout bounds how long the listener waits for a request's
	// headers.
	ReadHeaderTimeout time.Duration `toml:"read_header_timeout"`
	// ReadTimeout bounds reading a whole request, body included.
	ReadTimeout time.Duration `toml:"read_timeout"`
	// IdleTimeout closes a keep-alive connection idle this long.
	IdleTimeout time.Duration `toml:"idle_timeout"`
	// AllowedPaths are the request paths, relative to a provider's base URL,
	// an actor may call.
	AllowedPaths []string `toml:"allowed_paths"`
	// FailoverErrors is how many consecutive provider errors move an actor
	// to the next provider of its chain.
	FailoverErrors int `toml:"failover_errors"`
	// MaxRequestBytes caps an actor's request body.
	MaxRequestBytes int64 `toml:"max_request_bytes"`
	// WatchBufferEvents is how many live exchange events one watcher may
	// fall behind before it is dropped.
	WatchBufferEvents int `toml:"watch_buffer_events"`
}

// validate checks the listen address, the limits and the allowed paths of
// an enabled proxy.
func (m ModelProxy) validate() error {
	if !m.Enabled {
		return nil
	}
	if _, err := m.Port(); err != nil {
		return fmt.Errorf("config: observer.model_proxy.listen: %w", err)
	}
	if err := cmp.Or(
		positive("observer.model_proxy.read_header_timeout", m.ReadHeaderTimeout),
		positive("observer.model_proxy.read_timeout", m.ReadTimeout),
		positive("observer.model_proxy.idle_timeout", m.IdleTimeout),
		positive("observer.model_proxy.failover_errors", m.FailoverErrors),
		positive("observer.model_proxy.max_request_bytes", m.MaxRequestBytes),
		positive("observer.model_proxy.watch_buffer_events", m.WatchBufferEvents),
	); err != nil {
		return err
	}
	if len(m.AllowedPaths) == 0 {
		return errors.New("config: observer.model_proxy.allowed_paths must name at least one path when the model proxy is enabled")
	}
	for _, p := range m.AllowedPaths {
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p {
			return fmt.Errorf("config: observer.model_proxy.allowed_paths entry %q must be a clean path starting with /", p)
		}
	}
	return nil
}

// Port returns the port of Listen, which must be "host:port" with an empty
// or wildcard host and a port in 1-65535.
func (m ModelProxy) Port() (int, error) {
	host, portStr, err := net.SplitHostPort(m.Listen)
	if err != nil {
		return 0, fmt.Errorf("%q must be host:port: %w", m.Listen, err)
	}
	// Only a wildcard host answers on every scenario's gateway
	if host != "" {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.IsUnspecified() {
			return 0, fmt.Errorf("%q must listen on a wildcard address (0.0.0.0, :: or empty)", m.Listen)
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("%q must name a port in 1-65535", m.Listen)
	}
	return port, nil
}
