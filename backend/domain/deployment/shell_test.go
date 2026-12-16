package deployment

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// TestFindShell checks the first candidate shell that probes present (exit
// 0) is returned, later candidates are never tried once one succeeds.
func TestFindShell(t *testing.T) {
	f := &fakeDeployer{execFn: func(argv []string) (int, string, error) {
		if argv[2] == "/bin/bash" {
			return 0, "", nil
		}
		return 1, "", nil
	}}
	shell, err := FindShell(context.Background(), f, "container-1")
	if err != nil {
		t.Fatalf("FindShell() = %v", err)
	}
	if shell != "/bin/bash" {
		t.Fatalf("FindShell() = %q, want /bin/bash", shell)
	}
	if len(f.execed) != 1 {
		t.Fatalf("probed %d shells, want 1 (stopped at the first hit)", len(f.execed))
	}
}

// TestFindShellFallsThrough checks a missing first candidate is skipped in
// favor of the next one that probes present.
func TestFindShellFallsThrough(t *testing.T) {
	f := &fakeDeployer{execFn: func(argv []string) (int, string, error) {
		if argv[2] == "/bin/sh" {
			return 0, "", nil
		}
		return 1, "", nil
	}}
	shell, err := FindShell(context.Background(), f, "container-1")
	if err != nil {
		t.Fatalf("FindShell() = %v", err)
	}
	if shell != "/bin/sh" {
		t.Fatalf("FindShell() = %q, want /bin/sh", shell)
	}
	if len(f.execed) != 2 {
		t.Fatalf("probed %d shells, want 2 (bash missing, then sh)", len(f.execed))
	}
}

// TestFindShellNoneFound checks a container with none of the candidate
// shells fails with an error naming the container, not a silent empty
// result.
func TestFindShellNoneFound(t *testing.T) {
	f := &fakeDeployer{execFn: func([]string) (int, string, error) { return 1, "", nil }}
	_, err := FindShell(context.Background(), f, "container-1")
	if err == nil {
		t.Fatal("FindShell() = nil, want an error")
	}
	if !strings.Contains(err.Error(), "container-1") {
		t.Fatalf("FindShell() error = %v, want it to name the container", err)
	}
	if len(f.execed) != len(candidateShells) {
		t.Fatalf("probed %d shells, want all %d candidates tried", len(f.execed), len(candidateShells))
	}
}

// TestFindShellProbeError checks a probe failure (not just a nonzero exit)
// is surfaced rather than silently treated as "not found".
func TestFindShellProbeError(t *testing.T) {
	f := &fakeDeployer{execErr: true}
	if _, err := FindShell(context.Background(), f, "container-1"); err == nil {
		t.Fatal("FindShell() = nil, want the exec error")
	}
}

// TestFindConsole checks a vm node's container (consoleProbeArgv exits 0
// with the console broadcast socket's path) gets a socat bridge onto it, on
// plain stdio (a bridge has no TTY) as the image's default user.
func TestFindConsole(t *testing.T) {
	f := &fakeDeployer{execCode: 0, execOut: "/run/qemu-runner/console.sock\n"}
	bridge, ok, err := FindConsole(context.Background(), f, "container-1")
	if err != nil {
		t.Fatalf("FindConsole() = %v", err)
	}
	if !ok {
		t.Fatal("FindConsole() ok = false, want true")
	}
	want := []string{"socat", "-", "UNIX-CONNECT:/run/qemu-runner/console.sock"}
	if !slices.Equal(bridge.Argv, want) || bridge.User != "" {
		t.Fatalf("FindConsole() = %+v, want %v as the default user", bridge, want)
	}
}

// TestFindConsoleNotAVM checks an ordinary container (no qemu_runner.console
// module, so the probe exits nonzero) is reported as "not a vm node" rather
// than an error, so Shell falls back to FindShell.
func TestFindConsoleNotAVM(t *testing.T) {
	f := &fakeDeployer{execCode: 1}
	_, ok, err := FindConsole(context.Background(), f, "container-1")
	if err != nil {
		t.Fatalf("FindConsole() = %v", err)
	}
	if ok {
		t.Fatal("FindConsole() ok = true, want false for a non-vm container")
	}
}

// TestFindConsoleEmptyPath checks a zero exit with no recorded path yet (the
// launcher hasn't allocated the console pty) is also "not ready", not a
// false-positive bridge onto an empty path.
func TestFindConsoleEmptyPath(t *testing.T) {
	f := &fakeDeployer{execCode: 0, execOut: "  \n"}
	_, ok, err := FindConsole(context.Background(), f, "container-1")
	if err != nil {
		t.Fatalf("FindConsole() = %v", err)
	}
	if ok {
		t.Fatal("FindConsole() ok = true, want false for an empty path")
	}
}

// TestFindConsoleRejectsMalformedPath checks output that doesn't look like a
// plain absolute path -- an embedded comma (a socat address-option
// separator), or stray text ahead of the real path (as combined stdout+
// stderr could produce) -- is rejected rather than spliced verbatim into the
// socat command line.
func TestFindConsoleRejectsMalformedPath(t *testing.T) {
	cases := []string{
		"/run/qemu-runner/console.sock,fork,exec:'/bin/sh'\n",
		"a warning on stderr\n/run/qemu-runner/console.sock\n",
	}
	for _, out := range cases {
		f := &fakeDeployer{execCode: 0, execOut: out}
		if _, _, err := FindConsole(context.Background(), f, "container-1"); err == nil {
			t.Errorf("FindConsole() with output %q = nil error, want one", out)
		}
	}
}

// TestFindConsoleProbeError checks a probe failure (not just a nonzero exit)
// is surfaced rather than silently treated as "not a vm node".
func TestFindConsoleProbeError(t *testing.T) {
	f := &fakeDeployer{execErr: true}
	if _, _, err := FindConsole(context.Background(), f, "container-1"); err == nil {
		t.Fatal("FindConsole() = nil, want the exec error")
	}
}

// TestVMBridges checks FindDisplay and FindQMP bridge onto their fixed
// address in a vm node's container, the QMP bridge as the qemu user who
// owns the socket, report an ordinary container (probe exit nonzero) as no
// bridge, and surface a probe failure.
func TestVMBridges(t *testing.T) {
	finders := []struct {
		name string
		find func(context.Context, Deployer, string) (Bridge, bool, error)
		want []string
		user string
	}{
		{"display", FindDisplay, []string{"socat", "-", "TCP-CONNECT:127.0.0.1:5900"}, ""},
		// The idle timeout ends a QMP bridge nobody closed
		{"qmp", FindQMP, []string{"socat", "-T", "660", "-", "UNIX-CONNECT:/run/qemu-runner/qmp.sock"}, "qemu"},
	}
	for _, f := range finders {
		t.Run(f.name+" on a vm container", func(t *testing.T) {
			bridge, ok, err := f.find(context.Background(), &fakeDeployer{execOut: "/run/qemu-runner/console.sock\n"}, "c1")
			want := f.want
			if err != nil || !ok || !slices.Equal(bridge.Argv, want) || bridge.User != f.user {
				t.Fatalf("= %+v, %v, %v; want %v as %q, true, nil", bridge, ok, err, want, f.user)
			}
		})
		t.Run(f.name+" on an ordinary container", func(t *testing.T) {
			bridge, ok, err := f.find(context.Background(), &fakeDeployer{execCode: 1}, "c1")
			if err != nil || ok || bridge.Argv != nil {
				t.Fatalf("= %+v, %v, %v; want no bridge, false, nil", bridge, ok, err)
			}
		})
		t.Run(f.name+" probe failure", func(t *testing.T) {
			_, _, err := f.find(context.Background(), &fakeDeployer{execErr: true}, "c1")
			if err == nil || !strings.Contains(err.Error(), "probe "+f.name) {
				t.Fatalf("err = %v, want the probe error", err)
			}
		})
	}
}
