import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { checkFromWire, hostUsageFromWire } from './diagnostics';
import { CheckResultSchema } from './generated/heracles/v1/diagnostics_pb';
import { HostUsageSchema } from './generated/heracles/v1/hostusage_pb';

describe('checkFromWire', () => {
  it('copies a check and keeps its level and group', () => {
    const wire = create(CheckResultSchema, {
      id: 'docker_daemon',
      label: 'Docker daemon',
      status: 'error',
      detail: 'permission denied',
      fixHint: 'sudo usermod -aG docker $USER',
      group: 'core',
      scope: '',
    });
    expect(checkFromWire(wire)).toEqual({
      id: 'docker_daemon',
      label: 'Docker daemon',
      status: 'error',
      detail: 'permission denied',
      fixHint: 'sudo usermod -aG docker $USER',
      group: 'core',
      scope: '',
    });
  });

  it('carries the disk figures of the disk_space check, and none for the others', () => {
    const disk = create(CheckResultSchema, {
      id: 'disk_space',
      status: 'ok',
      group: 'core',
      disk: { usedBytes: 400n, totalBytes: 1000n, thresholdBytes: 100n },
    });
    expect(checkFromWire(disk).disk).toEqual({ usedBytes: 400, totalBytes: 1000, minFreeBytes: 100 });
    expect(
      checkFromWire(create(CheckResultSchema, { id: 'kvm', status: 'ok', group: 'core' })).disk,
    ).toBeUndefined();
  });

  it('shows a level or a group it does not know as a warning in the core group', () => {
    const wire = create(CheckResultSchema, { id: 'x', status: 'fatal', group: 'later' });
    expect(checkFromWire(wire).status).toBe('warning');
    expect(checkFromWire(wire).group).toBe('core');
  });
});

describe('hostUsageFromWire', () => {
  it('orders the cores by index and turns the byte counts into numbers', () => {
    const wire = create(HostUsageSchema, {
      cpuPercent: 31.5,
      cpuCores: [
        { index: 1, percent: 40 },
        { index: 0, percent: 23 },
      ],
      memUsedBytes: 12_000_000_000n,
      memTotalBytes: 33_000_000_000n,
    });
    expect(hostUsageFromWire(wire)).toEqual({
      cpuPercent: 31.5,
      corePercents: [23, 40],
      memUsedBytes: 12_000_000_000,
      memTotalBytes: 33_000_000_000,
    });
  });
});
