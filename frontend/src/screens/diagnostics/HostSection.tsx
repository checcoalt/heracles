import { Meter } from '../../components';
import { formatBytes } from '../../format/bytes';
import { CpuIcon, WarningIcon } from '../../icons';
import { busiestCore, HIGH_PERCENT } from './diagnosis';
import type { CheckResult } from './types';
import type { HostUsage } from '../../hooks/useHostUsage';
import { clock } from '../../format/clock';

export interface HostSectionProps {
  /** The latest sample; null until the first one lands. */
  usage: HostUsage | null;
  /** CPU has stayed above the threshold long enough to warn. */
  cpuHigh: boolean;
  /** The disk_space check, whose figures draw the disk meter. */
  disk: CheckResult | undefined;
  /** The checks have not reported yet, so the disk figures are not known either. */
  checking: boolean;
  /** The last sample failed: the figures are from this time. */
  staleSince?: Date | undefined;
}

const pct = (n: number) => `${String(Math.round(n))}%`;

/** Host load: CPU with its per-core bars, memory, and the free space of the scenarios folder. */
export function HostSection({ usage, cpuHigh, disk, checking, staleSince }: HostSectionProps) {
  const stale = staleSince !== undefined;
  const loading = usage === null;
  const busiest = usage ? busiestCore(usage.corePercents) : undefined;
  const figures = disk?.disk;
  const free = figures ? figures.totalBytes - figures.usedBytes : 0;
  return (
    <section className="sc-diag-host" aria-labelledby="sc-diag-host-title">
      <div className="sc-diag-section-head">
        <h2 id="sc-diag-host-title" className="sc-diag-h2">
          Host
        </h2>
        {stale ? (
          <span className="sc-diag-note is-warning">
            <WarningIcon className="hs-icon" aria-hidden />
            Not updated since {clock(staleSince, true)}, retrying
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
          valueText={usage ? pct(usage.cpuPercent) : ''}
          detail={usage ? `of ${String(usage.corePercents.length)} cores` : undefined}
        >
          {usage && usage.corePercents.length > 0 && (
            <div className="sc-diag-cores">
              <div className="sc-diag-cores__bars" aria-hidden>
                {usage.corePercents.map((p, i) => (
                  <span key={i} className="sc-diag-cores__bar">
                    <span className="sc-diag-cores__fill" style={{ height: pct(p) }} />
                  </span>
                ))}
              </div>
              {busiest && (
                <p className="sc-diag-cores__caption">
                  Busiest: core {busiest.index}, {pct(busiest.percent)}
                </p>
              )}
            </div>
          )}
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
              ? `used of ${formatBytes(usage.memTotalBytes)} (${pct((usage.memUsedBytes / usage.memTotalBytes) * 100)})`
              : undefined
          }
        />
        <Meter
          label="Disk, scenarios folder"
          loading={checking}
          value={figures ? figures.usedBytes : null}
          max={figures?.totalBytes ?? 0}
          warnAt={figures ? figures.totalBytes - figures.minFreeBytes : undefined}
          warningLabel="Low space"
          valueText={figures ? `${formatBytes(free)} free` : 'Not measured'}
          detail={
            figures
              ? `of ${formatBytes(figures.totalBytes)}; warns under ${formatBytes(figures.minFreeBytes)}`
              : (disk?.detail ?? 'The backend sent no disk figures.')
          }
        />
      </div>
    </section>
  );
}
