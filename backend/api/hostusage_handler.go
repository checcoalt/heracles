package api

import (
	"context"

	"heracles/backend/orchestration/hostusage"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// HostUsageSampler is the orchestration surface the handler delegates to. It
// is the narrow slice of the host-usage service the api layer needs, so the
// handler can be tested against a fake.
type HostUsageSampler interface {
	// Sample returns one host-wide usage snapshot.
	Sample(ctx context.Context) (hostusage.Usage, error)
}

// HostUsageHandler serves the HostUsageService contract by delegating to a
// HostUsageSampler.
type HostUsageHandler struct {
	usage HostUsageSampler
}

// NewHostUsageHandler builds a handler over the given host-usage sampler.
func NewHostUsageHandler(usage HostUsageSampler) *HostUsageHandler {
	return &HostUsageHandler{usage: usage}
}

// HostUsageHandler implements the generated Connect server interface.
var _ heraclesv1connect.HostUsageServiceHandler = (*HostUsageHandler)(nil)

// Sample takes one host-wide usage snapshot.
func (h *HostUsageHandler) Sample(ctx context.Context, _ *connect.Request[heraclesv1.SampleRequest]) (*connect.Response[heraclesv1.HostUsage], error) {
	u, err := h.usage.Sample(ctx)
	if err != nil {
		return nil, internalError(err)
	}
	return connect.NewResponse(toProtoHostUsage(u)), nil
}

// toProtoHostUsage encodes a hostusage.Usage into its wire form.
func toProtoHostUsage(u hostusage.Usage) *heraclesv1.HostUsage {
	out := &heraclesv1.HostUsage{
		CpuPercent: u.CPUPercent,
		CpuCores: mapSlice(u.CPUCores, func(c hostusage.CPUCore) *heraclesv1.CPUCore {
			return &heraclesv1.CPUCore{Index: clampInt32(c.Index), Percent: c.Percent}
		}),
		MemUsedBytes:  u.MemUsedBytes,
		MemTotalBytes: u.MemTotalBytes,
	}
	if d := u.Disk; d != nil {
		out.Disk = &heraclesv1.DiskUsage{TotalBytes: d.Total, FreeBytes: d.Free, MinFreeBytes: d.MinFree}
	}
	return out
}
