import type { CheckResult } from '../features/diagnostics/types';
import type { HostUsage } from '../features/hostUsage/types';
import { diagnosticsClient, hostUsageClient } from './client';
import { call } from './errors';
import { CheckStatus, type CheckResult as WireCheckResult } from './generated/heracles/v1/diagnostics_pb';
import type { HostUsage as WireHostUsage } from './generated/heracles/v1/hostusage_pb';

const LEVEL: Record<CheckStatus, CheckResult['status']> = {
  // The backend always names a level.
  [CheckStatus.UNSPECIFIED]: 'error',
  [CheckStatus.OK]: 'ok',
  [CheckStatus.INFO]: 'info',
  [CheckStatus.WARNING]: 'warning',
  [CheckStatus.ERROR]: 'error',
};

/** One wire check result as the page reads it. */
export function checkFromWire(c: WireCheckResult): CheckResult {
  return {
    id: c.id,
    label: c.label,
    status: LEVEL[c.status],
    detail: c.detail,
    fixHint: c.fixHint,
    scope: c.scope,
  };
}

/** One wire usage sample as the pages read it. */
export function hostUsageFromWire(u: WireHostUsage): HostUsage {
  return {
    cpuPercent: u.cpuPercent,
    cores: u.cpuCores.map((c) => ({ index: c.index, percent: c.percent })),
    memUsedBytes: Number(u.memUsedBytes),
    memTotalBytes: Number(u.memTotalBytes),
    ...(u.disk && {
      disk: {
        totalBytes: Number(u.disk.totalBytes),
        freeBytes: Number(u.disk.freeBytes),
        minFreeBytes: Number(u.disk.minFreeBytes),
      },
    }),
  };
}

/** The calls of the Diagnostics page, as its props name them. */
export const diagnosticsApi = {
  /** Runs every host check, in the backend's order. */
  runAll: (): Promise<CheckResult[]> =>
    call(async () => (await diagnosticsClient.runAll({})).checks.map(checkFromWire)),
  /** Takes one host usage sample; resolves after the backend's sample window. */
  sampleHost: (signal: AbortSignal): Promise<HostUsage> =>
    call(async () => hostUsageFromWire(await hostUsageClient.sample({}, { signal }))),
};
