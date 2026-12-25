import { useEffect, useState } from 'react';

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

/** The shortest gap between two samples, so a fast answer never spins. */
const SAMPLE_GAP_MS = 1000;
/** The wait before sampling again after a failed sample. */
const RETRY_MS = 3000;

/**
 * The host's usage, sample after sample, while `active` and the tab is visible: the last sample,
 * and since when it is stale once a newer one failed.
 */
export function useHostUsage(
  sample: () => Promise<HostUsage>,
  active = true,
): { usage: HostUsage | null; staleSince: Date | undefined } {
  const [usage, setUsage] = useState<HostUsage | null>(null);
  const [staleSince, setStaleSince] = useState<Date>();
  useEffect(() => {
    if (!active) return;
    const live = { cancelled: false };
    const stopped = () => live.cancelled;
    let timer: number | undefined;
    let lastGood: Date | undefined;
    const next = (ms: number) => {
      timer = window.setTimeout(() => void tick(), ms);
    };
    const tick = async () => {
      if (stopped()) return;
      if (document.hidden) {
        next(SAMPLE_GAP_MS);
        return;
      }
      const started = Date.now();
      try {
        const u = await sample();
        if (stopped()) return;
        lastGood = new Date();
        setUsage(u);
        setStaleSince(undefined);
        next(Math.max(0, SAMPLE_GAP_MS - (Date.now() - started)));
      } catch {
        if (stopped()) return;
        if (lastGood) setStaleSince(lastGood);
        next(RETRY_MS);
      }
    };
    void tick();
    return () => {
      live.cancelled = true;
      window.clearTimeout(timer);
    };
  }, [sample, active]);
  return { usage, staleSince };
}
