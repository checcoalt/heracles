/** The outcome levels of a host check, as DiagnosticsService reports them. */
export type CheckLevel = 'ok' | 'warning' | 'error' | 'info';

/** The free space figures of the disk_space check (planned backend fields). */
export interface DiskFigures {
  usedBytes: number;
  totalBytes: number;
  /** Below this much free space the check warns (`diagnostics.min_free_bytes`). */
  minFreeBytes: number;
}

/** One host check's outcome. Mirrors heracles.v1.CheckResult. */
export interface CheckResult {
  id: string;
  label: string;
  status: CheckLevel;
  detail: string;
  /** Shell commands that fix it; empty when none applies. */
  fixHint: string;
  group: 'core' | 'capabilities' | 'images';
  /** Who needs the check ("vm nodes"); empty for every scenario, "informational" for images. */
  scope: string;
  /** Only on disk_space, once the backend sends them. */
  disk?: DiskFigures;
}

/** One host-wide usage sample. Mirrors heracles.v1.HostUsage. */
export interface HostUsage {
  cpuPercent: number;
  /** Per core, by index. */
  corePercents: readonly number[];
  memUsedBytes: number;
  memTotalBytes: number;
}
