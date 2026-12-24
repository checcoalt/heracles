package harness

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// buildOnce, binPath, prebuilt and buildErr memoize Build: every test of one
// run starts the same binary.
var (
	buildOnce sync.Once
	binPath   string
	prebuilt  bool
	buildErr  error
)

// prebuiltSuffix names the heracles binary the suite starts instead of building
// one, next to the test binary: a run as root may have no Go toolchain on PATH.
const prebuiltSuffix = ".backend"

// Build returns the heracles binary the suite starts: the test
// binary's path plus prebuiltSuffix when that file exists, else backend/cmd/heracles of the checkout at root compiled once
// per test binary. It fails t when the build fails.
func Build(t testing.TB, root string) string {
	t.Helper()
	buildOnce.Do(func() {
		if bin := prebuiltBinary(); bin != "" {
			binPath, prebuilt = bin, true
			return
		}
		binPath, buildErr = build(root)
	})
	if buildErr != nil {
		t.Fatalf("harness: build heracles binary: %v", buildErr)
	}
	return binPath
}

// Run runs m's tests, then removes the binary Build compiled, and returns
// the exit code: a TestMain calls os.Exit(harness.Run(m)).
func Run(m *testing.M) int {
	code := m.Run()
	if binPath != "" && !prebuilt {
		_ = os.RemoveAll(filepath.Dir(binPath))
	}
	return code
}

// prebuiltBinary returns the prebuilt binary to start, or "" when there is none.
func prebuiltBinary() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if info, err := os.Stat(exe + prebuiltSuffix); err == nil && info.Mode().IsRegular() {
		return exe + prebuiltSuffix
	}
	return ""
}

// build compiles the binary into a new temporary directory, outside any one
// test's temporary directory because every test uses it.
func build(root string) (string, error) {
	dir, err := os.MkdirTemp("", "heracles-e2e-bin-*")
	if err != nil {
		return "", err
	}
	out := filepath.Join(dir, "heracles")
	// #nosec G204 -- fixed argv, no user input.
	cmd := exec.CommandContext(context.Background(), "go", "build", "-o", out, "./cmd/heracles")
	cmd.Dir = filepath.Join(root, "backend")
	if output, err := cmd.CombinedOutput(); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("%w\n%s", err, output)
	}
	return out, nil
}
