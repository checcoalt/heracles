import { LoadFailedNotice, StaleNotice } from '../../features/loading/LoadFailed';
import type { Resource } from '../../hooks/useResource';
import { SpinnerIcon } from '../../icons';

export interface SignalsNoticeProps {
  /** The read of the nodes' signals from their code. */
  signals: Pick<Resource<unknown>, 'status' | 'failure' | 'stale' | 'reload'>;
}

/**
 * Why the canvas shows no signal pins or wires: their read is running, or failed, with the reason
 * and Retry. Once they are on the canvas, only that they could not be read again.
 */
export function SignalsNotice({ signals }: SignalsNoticeProps) {
  if (signals.status === 'ready')
    return signals.stale ? (
      <StaleNotice what="the signals" {...signals.stale} onRetry={signals.reload} />
    ) : null;
  if (signals.status === 'failed')
    return <LoadFailedNotice what="the signals" reason={signals.failure} onRetry={signals.reload} />;
  return (
    <p className="sc-ed__note" role="status">
      <SpinnerIcon className="hs-icon hs-spinner" aria-hidden />
      Reading signals...
    </p>
  );
}
