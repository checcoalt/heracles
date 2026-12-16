import { Meter, formatBytes } from '../../../components';
import { CpuIcon, DiskIcon, MemoryIcon } from '../../../icons';
import { ViewCard } from './ViewCard';

/** One reading of the host, taken every 2 s. */
export interface HostSample {
  /** CPU use, 0 to 100. */
  cpu: number;
  memoryUsed: number;
  memoryTotal: number;
  /** Free space on the disk holding the scenarios, in bytes. */
  diskFree: number;
  diskTotal: number;
  /** Below this free space deploys start failing: `[deployment] min_free_disk`. */
  diskMin: number;
  at: Date;
}

export interface HostResourcesProps {
  /** The last reading; undefined before the first one. */
  sample?: HostSample;
  /** The last reading failed: the values shown are the previous ones. */
  stale?: boolean;
  onClose: () => void;
}

/** Past this share of CPU or memory a meter warns. */
const WARN_SHARE = 0.9;

/** "36%". */
function percent(part: number, whole: number): string {
  return `${String(whole > 0 ? Math.round((part / whole) * 100) : 0)}%`;
}

/**
 * The host's CPU, memory and disk while editing or running, sampled every 2 s, in the canvas's
 * top-right corner. A meter warns past 90 percent, or when free disk falls under the deploy
 * minimum; a failed reading keeps the last values and says since when.
 */
export function HostResources({ sample, stale = false, onClose }: HostResourcesProps) {
  const loading = sample === undefined;
  const since = sample && `Not updated since ${sample.at.toLocaleTimeString('en-GB')}`;
  const common = { variant: 'compact' as const, stale, loading, note: stale ? since : undefined };
  return (
    <ViewCard title="Host resources" corner="top-end" onClose={onClose}>
      <div className="sc-view__meters">
        <Meter
          label="CPU"
          icon={CpuIcon}
          value={sample?.cpu ?? null}
          max={100}
          valueText={sample ? `${String(Math.round(sample.cpu))}%` : ''}
          warnAt={100 * WARN_SHARE}
          {...common}
        />
        <Meter
          label="Memory"
          icon={MemoryIcon}
          value={sample?.memoryUsed ?? null}
          max={sample?.memoryTotal ?? 0}
          valueText={sample ? formatBytes(sample.memoryUsed) : ''}
          detail={
            sample &&
            `of ${formatBytes(sample.memoryTotal)} (${percent(sample.memoryUsed, sample.memoryTotal)})`
          }
          warnAt={sample && sample.memoryTotal * WARN_SHARE}
          {...common}
        />
        <Meter
          label="Disk"
          icon={DiskIcon}
          value={sample ? sample.diskTotal - sample.diskFree : null}
          max={sample?.diskTotal ?? 0}
          valueText={sample ? `${formatBytes(sample.diskFree)} free` : ''}
          detail={sample && `deploys need ${formatBytes(sample.diskMin)}`}
          warning={sample ? sample.diskFree < sample.diskMin : undefined}
          warningLabel="Low"
          {...common}
        />
      </div>
    </ViewCard>
  );
}
