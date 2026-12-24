package capset

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestProcessMatchesTheKernelsStatus checks both masks against the ones
// /proc/self/status shows, whatever the test was started with.
func TestProcessMatchesTheKernelsStatus(t *testing.T) {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	effective, permitted, err := Process()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{fmt.Sprintf("CapEff:\t%016x\n", effective), fmt.Sprintf("CapPrm:\t%016x\n", permitted)} {
		if !strings.Contains(string(status), line) {
			t.Errorf("/proc/self/status lacks %q", line)
		}
	}
}
