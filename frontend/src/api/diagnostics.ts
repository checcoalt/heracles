import type { CheckResult } from '../screens/diagnostics/types';
import type { HostUsage } from '../hooks/useHostUsage';
import { diagnosticsClient, hostUsageClient } from './client';
import { call } from './errors';
import type { CheckResult as WireCheckResult } from './generated/heracles/v1/diagnostics_pb';
import type { HostUsage as WireHostUsage } from './generated/heracles/v1/hostusage_pb';

const LEVELS: readonly CheckResult['status'][] = ['ok', 'warning', 'error', 'info'];
const GROUPS: readonly CheckResult['group'][] = ['core', 'capabilities', 'images'];

/** One wire check result as the page reads it; an unknown level or group falls back to a safe one. */
export function checkFromWire(c: WireCheckResult): CheckResult {
  return {
    id: c.id,
    label: c.label,
    // A level this client does not know still blocks nothing by mistake: it shows as a warning.
    status: LEVELS.find((l) => l === c.status) ?? 'warning',
    detail: c.detail,
    fixHint: c.fixHint,
    group: GROUPS.find((g) => g === c.group) ?? 'core',
    scope: c.scope,
    // Only the disk_space check carries figures, and only when the filesystem could be read.
    ...(c.disk && {
      disk: {
        usedBytes: Number(c.disk.usedBytes),
        totalBytes: Number(c.disk.totalBytes),
        minFreeBytes: Number(c.disk.thresholdBytes),
      },
    }),
  };
}

/** One wire usage sample as the page reads it, its cores in index order. */
export function hostUsageFromWire(u: WireHostUsage): HostUsage {
  return {
    cpuPercent: u.cpuPercent,
    corePercents: [...u.cpuCores].sort((a, b) => a.index - b.index).map((c) => c.percent),
    memUsedBytes: Number(u.memUsedBytes),
    memTotalBytes: Number(u.memTotalBytes),
  };
}

/** The calls of the Diagnostics page, as its props name them. */
export const diagnosticsApi = {
  /** Runs every host check, in the backend's order. */
  runAll: (): Promise<CheckResult[]> =>
    call(async () => (await diagnosticsClient.runAll({})).checks.map(checkFromWire)),
  /** Runs one check again. */
  runCheck: (id: string): Promise<CheckResult> =>
    call(async () => checkFromWire(await diagnosticsClient.runCheck({ id }))),
  /** Takes one host usage sample; resolves after the backend's sample window. */
  sampleHost: (): Promise<HostUsage> => call(async () => hostUsageFromWire(await hostUsageClient.sample({}))),
};
