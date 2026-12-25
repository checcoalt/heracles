import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { checkFromWire, hostUsageFromWire } from './diagnostics';
import { CheckResultSchema, CheckStatus } from './generated/heracles/v1/diagnostics_pb';
import { HostUsageSchema } from './generated/heracles/v1/hostusage_pb';

describe('checkFromWire', () => {
  it('copies a check and names its level', () => {
    const wire = create(CheckResultSchema, {
      id: 'kvm',
      label: 'Virtualization',
      status: CheckStatus.WARNING,
      detail: 'missing',
      fixHint: 'sudo modprobe kvm_intel',
      scope: 'KVM-accelerated vm nodes',
    });
    expect(checkFromWire(wire)).toEqual({
      id: 'kvm',
      label: 'Virtualization',
      status: 'warning',
      detail: 'missing',
      fixHint: 'sudo modprobe kvm_intel',
      scope: 'KVM-accelerated vm nodes',
    });
    expect(
      [CheckStatus.OK, CheckStatus.INFO, CheckStatus.ERROR].map(
        (status) => checkFromWire({ ...wire, status }).status,
      ),
    ).toEqual(['ok', 'info', 'error']);
  });
});

describe('hostUsageFromWire', () => {
  it('keeps the number of each core and turns the byte counts into numbers', () => {
    const wire = create(HostUsageSchema, {
      cpuPercent: 31.5,
      cpuCores: [
        { index: 0, percent: 23 },
        { index: 2, percent: 40 },
      ],
      memUsedBytes: 12_000_000_000n,
      memTotalBytes: 33_000_000_000n,
      disk: { totalBytes: 1000n, freeBytes: 300n, minFreeBytes: 100n },
    });
    const usage = {
      cpuPercent: 31.5,
      cores: [
        { index: 0, percent: 23 },
        { index: 2, percent: 40 },
      ],
      memUsedBytes: 12_000_000_000,
      memTotalBytes: 33_000_000_000,
    };
    expect(hostUsageFromWire(wire)).toEqual({
      ...usage,
      disk: { totalBytes: 1000, freeBytes: 300, minFreeBytes: 100 },
    });
    // A disk the backend could not read is left out.
    expect(hostUsageFromWire({ ...wire, disk: undefined })).toEqual(usage);
  });
});
