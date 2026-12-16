package config

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/netip"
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

// validateListenAddress checks api.address is host:port with an IP literal
// or empty host: a host name would hide which interface the control plane
// sits on, which the hardware medium needs to keep that interface on the
// host.
func validateListenAddress(addr string) error {
	if err := required("api.address", addr); err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return fmt.Errorf("config: api.address %q must be host:port", addr)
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

// UI holds the web client's timings. The backend only serves them through
// GetConfig, in whole milliseconds.
type UI struct {
	// DeploymentPollInterval is how often the scenario editor re-reads the
	// open scenario's deployment status.
	DeploymentPollInterval time.Duration `toml:"deployment_poll_interval"`
	// ScenarioListRetryBackoff is the wait before each retry of a failed
	// scenario-list fetch; empty disables retries.
	ScenarioListRetryBackoff []time.Duration `toml:"scenario_list_retry_backoff"`
	// NodeMetricsPollInterval is how often a deployed node's metrics and an
	// open interface card's packet counters are re-sampled.
	NodeMetricsPollInterval time.Duration `toml:"node_metrics_poll_interval"`
	// HostUsagePollInterval is how often the canvas resource-usage panel
	// re-samples host CPU and memory while open.
	HostUsagePollInterval time.Duration `toml:"host_usage_poll_interval"`
	// SignalsPollInterval is how often the runtime panel's Signals tab
	// re-reads the signal values while shown.
	SignalsPollInterval time.Duration `toml:"signals_poll_interval"`
	// AutosaveDebounce is the idle time after a canvas edit before autosave
	// writes the topology.
	AutosaveDebounce time.Duration `toml:"autosave_debounce"`
	// UndoCoalesceWindow is the gap under which consecutive canvas edits (a
	// drag's per-frame moves) merge into one undo entry.
	UndoCoalesceWindow time.Duration `toml:"undo_coalesce_window"`
	// CopyFeedback is how long a copied item shows its "copied" state.
	CopyFeedback time.Duration `toml:"copy_feedback"`
	// ToastDuration is how long an info or success toast stays up.
	ToastDuration time.Duration `toml:"toast_duration"`
	// ErrorToastDuration is how long an error toast stays up.
	ErrorToastDuration time.Duration `toml:"error_toast_duration"`
	// ToolbarAutoHideDelay is how long the pointer must sit still before the
	// canvas toolbar fades out.
	ToolbarAutoHideDelay time.Duration `toml:"toolbar_auto_hide_delay"`
	// UploadRowLinger is how long a finished or failed file upload stays in
	// the scenario files panel's progress list.
	UploadRowLinger time.Duration `toml:"upload_row_linger"`
	// EditingHeartbeat is how often an open scenario editor reports its
	// editing session as reachable.
	EditingHeartbeat time.Duration `toml:"editing_heartbeat"`
	// CanvasRefitDebounce is how long the window must stop resizing before
	// the canvas refits its content.
	CanvasRefitDebounce time.Duration `toml:"canvas_refit_debounce"`
	// SourceRequestTimeout bounds each load or save of the scenario's
	// sources by the editor.
	SourceRequestTimeout time.Duration `toml:"source_request_timeout"`
}

// validate checks every timing, and every backoff step, is at least 1ms.
func (u UI) validate() error {
	if err := cmp.Or(
		atLeastMillisecond("ui.deployment_poll_interval", u.DeploymentPollInterval),
		atLeastMillisecond("ui.node_metrics_poll_interval", u.NodeMetricsPollInterval),
		atLeastMillisecond("ui.host_usage_poll_interval", u.HostUsagePollInterval),
		atLeastMillisecond("ui.signals_poll_interval", u.SignalsPollInterval),
		atLeastMillisecond("ui.autosave_debounce", u.AutosaveDebounce),
		atLeastMillisecond("ui.undo_coalesce_window", u.UndoCoalesceWindow),
		atLeastMillisecond("ui.copy_feedback", u.CopyFeedback),
		atLeastMillisecond("ui.toast_duration", u.ToastDuration),
		atLeastMillisecond("ui.error_toast_duration", u.ErrorToastDuration),
		atLeastMillisecond("ui.toolbar_auto_hide_delay", u.ToolbarAutoHideDelay),
		atLeastMillisecond("ui.upload_row_linger", u.UploadRowLinger),
		atLeastMillisecond("ui.editing_heartbeat", u.EditingHeartbeat),
		atLeastMillisecond("ui.canvas_refit_debounce", u.CanvasRefitDebounce),
		atLeastMillisecond("ui.source_request_timeout", u.SourceRequestTimeout),
	); err != nil {
		return err
	}
	// Each backoff step is a real wait
	for i, d := range u.ScenarioListRetryBackoff {
		if err := atLeastMillisecond(fmt.Sprintf("ui.scenario_list_retry_backoff[%d]", i), d); err != nil {
			return err
		}
	}
	return nil
}

// Editing holds the policy for the editing sessions browser tabs open on a
// scenario.
type Editing struct {
	// UnreachableAfter is the silence after which a session is reported as
	// not reachable; it must exceed ui.editing_heartbeat.
	UnreachableAfter time.Duration `toml:"unreachable_after"`
}

// validate checks unreachable_after is positive and longer than u's
// editing heartbeat.
func (e Editing) validate(u UI) error {
	if err := positive("editing.unreachable_after", e.UnreachableAfter); err != nil {
		return err
	}
	if e.UnreachableAfter <= u.EditingHeartbeat {
		return errors.New("config: editing.unreachable_after must be longer than ui.editing_heartbeat")
	}
	return nil
}
