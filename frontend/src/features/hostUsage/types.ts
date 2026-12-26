/** One CPU core's share; an offline core is left out, so the numbers may have gaps. */
export interface CoreUsage {
  index: number;
  percent: number;
}

/** One host-wide usage sample. Mirrors heracles.v1.HostUsage. */
export interface HostUsage {
  /** The share of the whole host: 100 means every core busy. */
  cpuPercent: number;
  /** By index. */
  cores: readonly CoreUsage[];
  memUsedBytes: number;
  memTotalBytes: number;
  /** The filesystem of the scenarios folder; undefined when the backend cannot read it. */
  disk?: DiskUsage | undefined;
}

/** A filesystem's size, what is left of it, and below how much the disk_space check warns. */
export interface DiskUsage {
  totalBytes: number;
  freeBytes: number;
  minFreeBytes: number;
}
