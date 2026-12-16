package harness

import (
	"os"
	"testing"
)

// TestPrebuiltBinaryPrefersTheEnvironment checks BinaryEnv wins over the
// file next to the test binary, and that nothing found means a build.
func TestPrebuiltBinaryPrefersTheEnvironment(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(BinaryEnv, "")
	if got := prebuiltBinary(); got != "" {
		t.Fatalf("prebuiltBinary() = %q with nothing prebuilt, want empty", got)
	}

	sibling := exe + prebuiltSuffix
	if err := os.WriteFile(sibling, []byte("bin"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(sibling) })
	if got := prebuiltBinary(); got != sibling {
		t.Fatalf("prebuiltBinary() = %q, want the file next to the test binary %q", got, sibling)
	}

	t.Setenv(BinaryEnv, "/opt/heracles")
	if got := prebuiltBinary(); got != "/opt/heracles" {
		t.Fatalf("prebuiltBinary() = %q, want the environment's /opt/heracles", got)
	}
}
