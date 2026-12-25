//go:build e2e

package e2e

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestHostUsageSampleReportsPlausibleValues checks back-to-back Sample
// calls each return CPU shares in [0, 100], per core too, and memory and
// disk use within the host's non-zero totals.
func TestHostUsageSampleReportsPlausibleValues(t *testing.T) {
	srv := harness.Start(t)
	for call := 1; call <= 3; call++ {
		resp, err := srv.HostUsage.Sample(context.Background(), connect.NewRequest(&heraclesv1.SampleRequest{}))
		if err != nil {
			t.Fatalf("Sample %d: %v", call, err)
		}
		u := resp.Msg
		if u.GetCpuPercent() < 0 || u.GetCpuPercent() > 100 || len(u.GetCpuCores()) == 0 {
			t.Errorf("Sample %d: cpu_percent %v over %d cores, want [0, 100] and at least one core", call, u.GetCpuPercent(), len(u.GetCpuCores()))
		}
		for _, core := range u.GetCpuCores() {
			if core.GetPercent() < 0 || core.GetPercent() > 100 {
				t.Errorf("Sample %d: core %d percent = %v, want [0, 100]", call, core.GetIndex(), core.GetPercent())
			}
		}
		if u.GetMemTotalBytes() == 0 || u.GetMemUsedBytes() > u.GetMemTotalBytes() {
			t.Errorf("Sample %d: memory %d of %d bytes, want a non-zero total holding the used", call, u.GetMemUsedBytes(), u.GetMemTotalBytes())
		}
		if d := u.GetDisk(); d.GetTotalBytes() == 0 || d.GetFreeBytes() > d.GetTotalBytes() || d.GetMinFreeBytes() == 0 {
			t.Errorf("Sample %d: disk = %+v, want a non-zero total holding the free space, and the threshold", call, d)
		}
	}
}
