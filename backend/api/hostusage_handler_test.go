package api

import (
	"context"
	"errors"
	"testing"

	"heracles/backend/orchestration/hostusage"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

// fakeHostUsage is a programmable HostUsageSampler for handler tests.
type fakeHostUsage struct {
	usage hostusage.Usage
	err   error
}

func (f *fakeHostUsage) Sample(context.Context) (hostusage.Usage, error) { return f.usage, f.err }

func TestHostUsageSampleMapsResult(t *testing.T) {
	sampler := &fakeHostUsage{usage: hostusage.Usage{
		CPUPercent: 37.5,
		CPUCores: []hostusage.CPUCore{
			{Index: 0, Percent: 20},
			{Index: 1, Percent: 55},
		},
		MemUsedBytes:  2048,
		MemTotalBytes: 8192,
	}}
	h := NewHostUsageHandler(sampler)

	resp, err := h.Sample(context.Background(), connect.NewRequest(&heraclesv1.SampleRequest{}))
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}
	msg := resp.Msg
	if msg.GetCpuPercent() != 37.5 {
		t.Fatalf("CpuPercent = %v, want 37.5", msg.GetCpuPercent())
	}
	if msg.GetMemUsedBytes() != 2048 || msg.GetMemTotalBytes() != 8192 {
		t.Fatalf("mem = %d/%d, want 2048/8192", msg.GetMemUsedBytes(), msg.GetMemTotalBytes())
	}
	cores := msg.GetCpuCores()
	if len(cores) != 2 {
		t.Fatalf("got %d cores, want 2", len(cores))
	}
	if cores[0].GetIndex() != 0 || cores[0].GetPercent() != 20 {
		t.Fatalf("cores[0] = %+v", cores[0])
	}
	if cores[1].GetIndex() != 1 || cores[1].GetPercent() != 55 {
		t.Fatalf("cores[1] = %+v", cores[1])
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
