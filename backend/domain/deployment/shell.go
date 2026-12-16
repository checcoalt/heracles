package deployment

import (
	"context"
	"fmt"
	"regexp"
	"strings"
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

// FindConsole returns the bridge onto a vm node's guest console, and false
// when id is not a vm node's container or its console is not served yet.
// The launcher prints the path of the console's broadcast socket, which is
// checked before it reaches socat.
func FindConsole(ctx context.Context, dep Deployer, id string) (Bridge, bool, error) {
	code, out, err := dep.Exec(ctx, id, consoleProbeArgv)
	if err != nil {
		return Bridge{}, false, fmt.Errorf("probe console in %s: %w", id, err)
	}
	if code != 0 {
		return Bridge{}, false, nil
	}
	path := strings.TrimSpace(out)
	if path == "" {
		return Bridge{}, false, nil
	}
	// A comma would add a socat address option: only a plain absolute path passes
	if !validConsolePath.MatchString(path) {
		return Bridge{}, false, fmt.Errorf("probe console in %s: unexpected output %q", id, out)
	}
	return Bridge{Argv: []string{"socat", "-", "UNIX-CONNECT:" + path}}, true, nil
}

// validConsolePath matches an absolute path of ordinary filename characters.
var validConsolePath = regexp.MustCompile(`^/[a-zA-Z0-9_./-]+$`)

// vncAddr is where the launcher serves QEMU's VNC, on the container's loopback.
const vncAddr = "127.0.0.1:5900"

// Bridge is the exec session, opened with Deployer.OpenBridge, that bridges
// onto a socket inside a vm node's container: the command, and the user it
// runs as, empty for the image's default. socat reads plain stdio, so it
// sees EOF and exits when the session closes.
type Bridge struct {
	Argv []string
	User string
}

// FindDisplay returns the bridge onto a vm node's VNC framebuffer, and
// false when id is not a vm node's container.
func FindDisplay(ctx context.Context, dep Deployer, id string) (Bridge, bool, error) {
	return vmBridge(ctx, dep, id, "display", Bridge{Argv: []string{"socat", "-", "TCP-CONNECT:" + vncAddr}})
}

const (
	// qmpSockPath is where the launcher serves QEMU's QMP socket.
	qmpSockPath = "/run/qemu-runner/qmp.sock"
	// qmpUser owns the QMP socket: QEMU runs as it and creates the socket
	// in a directory only root and its group may enter. A node drops
	// CAP_DAC_OVERRIDE, so an exec as root could not reach it.
	qmpUser = "qemu"
	// qmpIdleSeconds ends a QMP bridge idle this long, one nobody closed:
	// QEMU serves one monitor client at a time. It is above the session's
	// 10 minute bound on one QMP call, so a long savevm is never cut.
	qmpIdleSeconds = "660"
)

// FindQMP returns the bridge onto a vm node's QMP socket, for the qmp
// client, run as the socket's owner, and false when id is not a vm node's
// container.
func FindQMP(ctx context.Context, dep Deployer, id string) (Bridge, bool, error) {
	return vmBridge(ctx, dep, id, "qmp", Bridge{
		Argv: []string{"socat", "-T", qmpIdleSeconds, "-", "UNIX-CONNECT:" + qmpSockPath},
		User: qmpUser,
	})
}

// vmBridge returns bridge, and false when id is not a vm node's container;
// what names the bridge in errors.
func vmBridge(ctx context.Context, dep Deployer, id, what string, bridge Bridge) (Bridge, bool, error) {
	code, _, err := dep.Exec(ctx, id, consoleProbeArgv)
	if err != nil {
		return Bridge{}, false, fmt.Errorf("probe %s in %s: %w", what, id, err)
	}
	if code != 0 {
		return Bridge{}, false, nil
	}
	return bridge, true, nil
}
