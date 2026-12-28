import { Meter } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { clock } from '../../../format/clock';
import { CoreBars } from '../../../features/hostUsage/CoreBars';
import { useSampled, type Sample } from '../../../hooks/useSampled';
import type { HostUsage } from '../../../features/hostUsage/types';
import { CpuIcon, MemoryIcon } from '../../../icons';
import { ViewCard } from './ViewCard';

export interface HostResourcesProps {
  /** Takes one host usage sample; it blocks for the sample window. */
  sampleHost: Sample<HostUsage>;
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
  const { value: usage, readAt, state } = useSampled(sampleHost);
  const failed = state === 'failed';
  const common = {
    variant: 'compact' as const,
    stale: failed,
    loading: usage === null,
    note: failed ? (readAt ? `Not updated since ${clock(readAt, true)}` : 'Cannot be read') : undefined,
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
