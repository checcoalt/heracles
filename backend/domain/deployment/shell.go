package deployment

import (
	"context"
	"fmt"
	"io"
)

// ShellCommand starts an interactive shell in a container: bash, or sh in one
// without it.
var ShellCommand = []string{"/bin/sh", "-c", "command -v bash >/dev/null && exec bash; exec sh"}

// Bridge is an exec session of socat that joins its caller to a socket inside a
// vm node's container. socat reads plain stdio, so it sees EOF and exits when the
// session closes.
type Bridge struct {
	// Address is the socket, as socat's address.
	Address string
	// User is who socat runs as, empty for the image's default.
	User string
}

// The bridges onto what the launcher serves in a vm node's container.
var (
	// ConsoleBridge reaches the guest's serial console.
	ConsoleBridge = Bridge{Address: "UNIX-CONNECT:/run/qemu-runner/console.sock"}
	// DisplayBridge reaches QEMU's VNC, on the container's loopback.
	DisplayBridge = Bridge{Address: "TCP-CONNECT:127.0.0.1:5900"}
	// QMPBridge reaches QEMU's monitor as the user that owns its socket: the
	// directory admits only root and QEMU's group, and a node drops
	// CAP_DAC_OVERRIDE, so an exec as root could not enter.
	QMPBridge = Bridge{Address: "UNIX-CONNECT:/run/qemu-runner/qmp.sock", User: "qemu"}
)

// Open opens the bridge in vm container id. It returns before socat connects: a
// failure to do so is what the first read returns.
func (b Bridge) Open(ctx context.Context, dep Deployer, id string) (io.ReadWriteCloser, error) {
	return dep.OpenBridge(ctx, id, b.User, []string{"socat", "-", b.Address})
}

// Reachable reports whether vm container id serves the bridge's socket yet, by
// connecting to it and leaving.
func (b Bridge) Reachable(ctx context.Context, dep Deployer, id string) (bool, error) {
	code, _, err := dep.Exec(ctx, id, []string{"socat", "-u", "OPEN:/dev/null", b.Address})
	if err != nil {
		return false, fmt.Errorf("probe %s in %s: %w", b.Address, id, err)
	}
	return code == 0, nil
}
