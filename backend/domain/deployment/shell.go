package deployment

import (
	"context"
	"fmt"
)

// candidateShells are the shells FindShell probes, in order.
var candidateShells = []string{"/bin/bash", "/bin/sh", "/usr/bin/bash", "/usr/bin/sh"}

// FindShell returns the first of candidateShells that is executable in
// container id, probed with "test -x".
func FindShell(ctx context.Context, dep Deployer, id string) (string, error) {
	for _, shell := range candidateShells {
		code, _, err := dep.Exec(ctx, id, []string{"test", "-x", shell})
		if err != nil {
			return "", fmt.Errorf("probe shell %q in %s: %w", shell, id, err)
		}
		if code == 0 {
			return shell, nil
		}
	}
	return "", fmt.Errorf("container %s: no usable shell found (tried %v)", id, candidateShells)
}

// consoleSockPath is where the launcher broadcasts the guest's serial console,
// once QEMU runs.
const consoleSockPath = "/run/qemu-runner/console.sock"

// ConsoleServed reports whether vm container id serves its guest's console yet.
func ConsoleServed(ctx context.Context, dep Deployer, id string) (bool, error) {
	code, _, err := dep.Exec(ctx, id, []string{"test", "-S", consoleSockPath})
	if err != nil {
		return false, fmt.Errorf("probe console in %s: %w", id, err)
	}
	return code == 0, nil
}

// Bridge is the exec session, opened with Deployer.OpenBridge, that bridges
// onto a socket inside a vm node's container: the command, and the user it
// runs as, empty for the image's default. socat reads plain stdio, so it
// sees EOF and exits when the session closes.
type Bridge struct {
	Argv []string
	User string
}

// The bridges onto what the launcher serves in a vm node's container.
var (
	// ConsoleBridge reaches the guest's serial console.
	ConsoleBridge = Bridge{Argv: []string{"socat", "-", "UNIX-CONNECT:" + consoleSockPath}}
	// DisplayBridge reaches QEMU's VNC, on the container's loopback.
	DisplayBridge = Bridge{Argv: []string{"socat", "-", "TCP-CONNECT:127.0.0.1:5900"}}
	// QMPBridge reaches QEMU's monitor as the user that owns its socket: the
	// directory admits only root and QEMU's group, and a node drops
	// CAP_DAC_OVERRIDE, so an exec as root could not enter. socat ends a bridge
	// idle for 660 s, one nobody closed, since QEMU serves one monitor client at
	// a time: that is above the session's 10 minute bound on one QMP call, so a
	// long savevm is never cut.
	QMPBridge = Bridge{Argv: []string{"socat", "-T", "660", "-", "UNIX-CONNECT:/run/qemu-runner/qmp.sock"}, User: "qemu"}
)
