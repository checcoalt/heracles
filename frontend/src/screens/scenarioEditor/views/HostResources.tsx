import { Meter, formatBytes } from '../../../components';
import { clock } from '../../../format/clock';
import { CoreBars } from '../../../features/hostUsage/CoreBars';
import { useHostUsage, type HostUsage } from '../../../hooks/useHostUsage';
import { CpuIcon, MemoryIcon } from '../../../icons';
import { ViewCard } from './ViewCard';

export interface HostResourcesProps {
  /** Takes one host usage sample; it blocks for the sample window. */
  sampleHost: () => Promise<HostUsage>;
  onClose: () => void;
}

/** Past this share of CPU or memory a meter warns. */
const WARN_SHARE = 0.9;

/**
 * The host's CPU, with a bar per core, and memory while editing or running, sampled as long as the
 * card is open, in the canvas's top-right corner. A meter warns past 90 percent; a failed reading
 * keeps the last values and says since when.
 */
export function HostResources({ sampleHost, onClose }: HostResourcesProps) {
  const { usage, staleSince } = useHostUsage(sampleHost);
  const common = {
    variant: 'compact' as const,
    stale: staleSince !== undefined,
    loading: usage === null,
    note: staleSince && `Not updated since ${clock(staleSince, true)}`,
  };
  const share = usage ? Math.round((usage.memUsedBytes / usage.memTotalBytes) * 100) : 0;
  return (
    <ViewCard title="Host resources" corner="top-end" onClose={onClose}>
      <div className="sc-view__meters">
        <Meter
          label="CPU"
          icon={CpuIcon}
          value={usage?.cpuPercent ?? null}
          max={100}
          valueText={usage ? `${String(Math.round(usage.cpuPercent))}%` : ''}
          warnAt={100 * WARN_SHARE}
          {...common}
        >
          {usage && <CoreBars cores={usage.cores} />}
        </Meter>
        <Meter
          label="Memory"
          icon={MemoryIcon}
          value={usage?.memUsedBytes ?? null}
          max={usage?.memTotalBytes ?? 0}
          valueText={usage ? formatBytes(usage.memUsedBytes) : ''}
          detail={usage ? `of ${formatBytes(usage.memTotalBytes)} (${String(share)}%)` : undefined}
          warnAt={usage ? usage.memTotalBytes * WARN_SHARE : undefined}
          {...common}
        />
      </div>
    </ViewCard>
  );
}
