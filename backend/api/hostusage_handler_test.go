package api

import (
	"context"
	"errors"
	"testing"

	"heracles/backend/orchestration/hostusage"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

// fakeHostUsage is a programmable HostUsageSampler for handler tests.
type fakeHostUsage struct {
	usage hostusage.Usage
	err   error
}

func (f *fakeHostUsage) Sample(context.Context) (hostusage.Usage, error) { return f.usage, f.err }

// TestHostUsageSampleMapsResult checks every figure reaches the wire, each core
// with its number, and that a disk nobody could read stays unset.
func TestHostUsageSampleMapsResult(t *testing.T) {
	sampler := &fakeHostUsage{usage: hostusage.Usage{
		CPUPercent: 37.5, CPUCores: []hostusage.CPUCore{{Index: 0, Percent: 20}, {Index: 2, Percent: 55}},
		MemUsedBytes: 2048, MemTotalBytes: 8192, Disk: &hostusage.Disk{Total: 100, Free: 30, MinFree: 20},
	}}
	want := &heraclesv1.HostUsage{
		CpuPercent: 37.5, CpuCores: []*heraclesv1.CPUCore{{Index: 0, Percent: 20}, {Index: 2, Percent: 55}},
		MemUsedBytes: 2048, MemTotalBytes: 8192, Disk: &heraclesv1.DiskUsage{TotalBytes: 100, FreeBytes: 30, MinFreeBytes: 20},
	}
	h := NewHostUsageHandler(sampler)
	for range 2 {
		resp, err := h.Sample(context.Background(), connect.NewRequest(&heraclesv1.SampleRequest{}))
		if err != nil || !proto.Equal(resp.Msg, want) {
			t.Fatalf("Sample = %v, %v; want %v", resp, err, want)
		}
		sampler.usage.Disk, want.Disk = nil, nil
	}
}

func TestHostUsageSampleError(t *testing.T) {
	h := NewHostUsageHandler(&fakeHostUsage{err: errors.New("boom")})

	_, err := h.Sample(context.Background(), connect.NewRequest(&heraclesv1.SampleRequest{}))
	if err == nil {
		t.Fatal("Sample with a failing sampler returned nil error")
	}
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}
