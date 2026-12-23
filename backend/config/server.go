package config

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"time"
)

// API holds the settings of the control-plane HTTP server.
type API struct {
	// Address is the host:port the server listens on (e.g. "127.0.0.1:8080"):
	// an IP literal, or an empty host for every interface.
	Address string `toml:"address"`
	// ReadHeaderTimeout bounds how long a client may take to send its
	// request headers.
	ReadHeaderTimeout time.Duration `toml:"read_header_timeout"`
	// ShutdownTimeout bounds the graceful shutdown of in-flight requests and
	// streams.
	ShutdownTimeout time.Duration `toml:"shutdown_timeout"`
	// IdleTimeout closes a keep-alive connection idle this long.
	IdleTimeout time.Duration `toml:"idle_timeout"`
	// CORSOrigin is the one exact browser origin allowed to call the API
	// cross-origin; empty disables CORS handling.
	CORSOrigin string `toml:"cors_origin"`
	// AllowedOrigins are the exact browser origins of a personal local
	// installation. While the GitHub integration is active, the server
	// refuses a request whose Host or Origin is not one of them.
	AllowedOrigins []string `toml:"allowed_origins"`
}

// validate checks the listener and its timeouts, and that every origin,
// the CORS one included, is an exact origin.
func (a API) validate() error {
	if err := cmp.Or(
		validateListenAddress(a.Address),
		positive("api.read_header_timeout", a.ReadHeaderTimeout),
		positive("api.shutdown_timeout", a.ShutdownTimeout),
		positive("api.idle_timeout", a.IdleTimeout),
		validateAllowedOrigins(a.AllowedOrigins),
	); err != nil {
		return err
	}
	if a.CORSOrigin != "" {
		if _, err := parseOrigin(a.CORSOrigin); err != nil {
			return fmt.Errorf("config: api.cors_origin %w", err)
		}
	}
	return nil
}

// validateListenAddress checks api.address is host:port with a port number
// and an IP literal or empty host: a host name would hide which interface the control plane
// sits on, which the hardware medium needs to keep that interface on the
// host.
func validateListenAddress(addr string) error {
	if err := required("api.address", addr); err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("config: api.address %q must be host:port", addr)
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("config: api.address %q must name a port from 0 to 65535", addr)
	}
	if _, err := netip.ParseAddr(host); host != "" && err != nil {
		return fmt.Errorf("config: api.address %q must use an IP literal or an empty host, not a host name", addr)
	}
	return nil
}

// validateAllowedOrigins checks every api.allowed_origins entry is an exact
// origin, whether or not the GitHub integration is enabled.
func validateAllowedOrigins(origins []string) error {
	for i, raw := range origins {
		if _, err := parseOrigin(raw); err != nil {
			return fmt.Errorf("config: api.allowed_origins[%d] %w", i, err)
		}
	}
	return nil
}

// AllowedOriginSet returns the canonical form of every distinct
// api.allowed_origins entry and the Host header each implies. Malformed
// entries, which Validate refuses, are skipped.
func (a API) AllowedOriginSet() (origins, hosts []string) {
	seen := map[string]bool{}
	for _, raw := range a.AllowedOrigins {
		o, err := parseOrigin(raw)
		if err != nil || seen[o.String()] {
			continue
		}
		seen[o.String()] = true
		origins = append(origins, o.String())
		hosts = append(hosts, o.HostHeader())
	}
	return origins, hosts
}

// Shell holds settings for the per-node interactive shell WebSocket.
type Shell struct {
	// ReadBufferBytes is the size of the buffer used to read a shell
	// session's output before forwarding it as a WebSocket frame.
	ReadBufferBytes int `toml:"read_buffer_bytes"`
	// MaxTerminalDimension bounds the rows and columns a resize frame may
	// ask for.
	MaxTerminalDimension int `toml:"max_terminal_dimension"`
}

// validate checks the buffer and the terminal bound are positive.
func (s Shell) validate() error {
	return cmp.Or(
		positive("shell.read_buffer_bytes", s.ReadBufferBytes),
		positive("shell.max_terminal_dimension", s.MaxTerminalDimension),
	)
}

// Display holds settings for the per-node VM display WebSocket, bridged
// from QEMU's VNC server.
type Display struct {
	// ReadBufferBytes is the size of the buffer a display session's
	// framebuffer updates are read into before forwarding.
	ReadBufferBytes int `toml:"read_buffer_bytes"`
}

// validate checks the buffer is positive.
func (d Display) validate() error {
	return positive("display.read_buffer_bytes", d.ReadBufferBytes)
}

// Editing holds the policy for the editing sessions browser tabs open on a
// scenario.
type Editing struct {
	// UnreachableAfter is the silence after which a session is reported as
	// not reachable; it must exceed editorHeartbeat.
	UnreachableAfter time.Duration `toml:"unreachable_after"`
}

// editorHeartbeat is how often an open editor reports its session, HEARTBEAT_MS
// in the web client's useEditingSession.ts.
const editorHeartbeat = 15 * time.Second

// validate checks unreachable_after outlasts the editor's heartbeat, so an
// open editor is never reported as unreachable between two of them.
func (e Editing) validate() error {
	if e.UnreachableAfter <= editorHeartbeat {
		return fmt.Errorf("config: editing.unreachable_after must be longer than %s, the period of an editor's reports", editorHeartbeat)
	}
	return nil
}
