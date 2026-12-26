import { wholePercent } from '../../format/percent';
import { Meter } from '../../components';
import { formatBytes } from '../../format/bytes';
import { CpuIcon, WarningIcon } from '../../icons';
import { CoreBars } from '../../features/hostUsage/CoreBars';
import { HIGH_PERCENT } from './diagnosis';
import type { HostUsage } from '../../features/hostUsage/types';
import { clock } from '../../format/clock';

export interface HostSectionProps {
  /** The latest sample; null until the first one lands. */
  usage: HostUsage | null;
  /** CPU has stayed above the threshold long enough to warn. */
  cpuHigh: boolean;
  /** The last sample failed: the figures are those of `readAt`, or none were ever read. */
  failed?: boolean;
  readAt?: Date | undefined;
}

/** Host load: CPU with its per-core bars, memory, and the free space of the scenarios folder. */
export function HostSection({ usage, cpuHigh, failed: stale = false, readAt }: HostSectionProps) {
  const loading = usage === null;
  const disk = usage?.disk;
  return (
    <section className="sc-diag-host" aria-labelledby="sc-diag-host-title">
      <div className="sc-diag-section-head">
        <h2 id="sc-diag-host-title" className="sc-diag-h2">
          Host
        </h2>
        {stale ? (
          <span className="sc-diag-note is-warning">
            <WarningIcon className="hs-icon" aria-hidden />
            {readAt ? `Not updated since ${clock(readAt, true)}` : 'Cannot be read'}, retrying
          </span>
        ) : (
          <span className="sc-diag-note">Updated every second</span>
        )}
      </div>
      <div className="sc-diag-meters">
        <Meter
          label="CPU"
          icon={CpuIcon}
          loading={loading}
          stale={stale}
          value={usage?.cpuPercent ?? null}
          max={100}
          warnAt={HIGH_PERCENT}
          warning={cpuHigh}
          valueText={usage ? wholePercent(usage.cpuPercent) : ''}
          detail={usage ? `of ${String(usage.cores.length)} cores` : undefined}
        >
          {usage && <CoreBars cores={usage.cores} />}
        </Meter>
        <Meter
          label="Memory"
          loading={loading}
          stale={stale}
          value={usage?.memUsedBytes ?? null}
          max={usage?.memTotalBytes ?? 0}
          warnAt={usage ? (usage.memTotalBytes * HIGH_PERCENT) / 100 : undefined}
          valueText={usage ? formatBytes(usage.memUsedBytes) : ''}
          detail={
            usage
              ? `used of ${formatBytes(usage.memTotalBytes)} (${wholePercent((usage.memUsedBytes / usage.memTotalBytes) * 100)})`
              : undefined
          }
        />
        <Meter
          label="Disk, scenarios folder"
          loading={loading}
          stale={stale}
          value={disk ? disk.totalBytes - disk.freeBytes : null}
          max={disk?.totalBytes ?? 0}
          warnAt={disk ? disk.totalBytes - disk.minFreeBytes : undefined}
          warningLabel="Low space"
          valueText={disk ? `${formatBytes(disk.freeBytes)} free` : 'Not measured'}
          detail={
            disk
              ? `of ${formatBytes(disk.totalBytes)}; warns under ${formatBytes(disk.minFreeBytes)}`
              : 'The Free disk space check says why.'
          }
        />
      </div>
    </section>
  );
}
