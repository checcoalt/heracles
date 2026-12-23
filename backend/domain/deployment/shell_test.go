package deployment

import (
	"context"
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

// TestConsoleServed checks the socket's presence tells whether the console is
// served, and that a probe failure is an error, not "not yet".
func TestConsoleServed(t *testing.T) {
	for code, want := range map[int]bool{0: true, 1: false} {
		if got, err := ConsoleServed(t.Context(), &fakeDeployer{execCode: code}, "c1"); err != nil || got != want {
			t.Errorf("exit %d: ConsoleServed = %v, %v, want %v", code, got, err, want)
		}
	}
	if _, err := ConsoleServed(t.Context(), &fakeDeployer{execErr: true}, "c1"); err == nil {
		t.Error("ConsoleServed = nil error, want the exec error")
	}
}
