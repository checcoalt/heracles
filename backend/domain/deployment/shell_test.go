package deployment

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestShellCommand checks the command runs bash where the container has it, and sh
// where it does not.
func TestShellCommand(t *testing.T) {
	for _, installed := range []string{"bash", "sh"} {
		bin := t.TempDir()
		for name, text := range map[string]string{"sh": "#!/bin/sh\necho sh\n", installed: "#!/bin/sh\necho " + installed + "\n"} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o700); err != nil { // #nosec G306 -- a program must be executable
				t.Fatal(err)
			}
		}
		cmd := exec.CommandContext(t.Context(), ShellCommand[0], ShellCommand[1:]...) // #nosec G204 -- the command under test
		cmd.Env = []string{"PATH=" + bin}
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != installed {
			t.Errorf("with %s installed the shell is %q, %v", installed, out, err)
		}
	}
}

// TestBridgeReachable checks the probe connects to the bridge's own address, its
// exit code tells whether something listens there, and a probe that could not run
// is an error, not "not yet".
func TestBridgeReachable(t *testing.T) {
	for code, want := range map[int]bool{0: true, 1: false} {
		var probe []string
		f := &fakeDeployer{execFn: func(argv []string) (int, string, error) { probe = argv; return code, "", nil }}
		got, err := DisplayBridge.Reachable(t.Context(), f, "c1")
		if err != nil || got != want {
			t.Errorf("exit %d: Reachable = %v, %v, want %v", code, got, err, want)
		}
		if !slices.Contains(probe, DisplayBridge.Address) {
			t.Errorf("probe = %v, want it to connect to %s", probe, DisplayBridge.Address)
		}
	}
	if _, err := DisplayBridge.Reachable(t.Context(), &fakeDeployer{execErr: true}, "c1"); err == nil {
		t.Error("Reachable = nil error, want the exec error")
	}
}
