import { useEffect, useRef, useState } from 'react';
import { Button, Dialog, DiffView, Skeleton } from '../../../components';
import { LoadFailedNotice } from '../../../features/loading/LoadFailed';
import { errorMessage } from '../../../format/errorMessage';
import { useSlow } from '../../../hooks/useSlow';
import type { VcsChange } from './types';
import { CHANGE_KIND } from './vcsText';

export interface FileChangeDialogProps {
  /** The file, as the Files panel names it. */
  path: string;
  /** Reads its change against the branch's last commit (DiffFile); undefined when there is none. */
  load: () => Promise<VcsChange | undefined>;
  onClose: () => void;
}

/** Where the change stands: read, failed, or being read. */
type Read =
  | { state: 'loading' }
  | { state: 'failed'; reason: string }
  | { state: 'ready'; change: VcsChange | undefined };

/**
 * One file's change since the branch's last commit, opened from its Git letter in the Files
 * panel: the diff, or why there is no text to compare, or that the file is as committed.
 */
export function FileChangeDialog({ path, load, onClose }: FileChangeDialogProps) {
  const [read, setRead] = useState<Read>({ state: 'loading' });
  const [attempt, setAttempt] = useState(0);
  const slow = useSlow(read.state === 'loading');
  // The latest reader, so a caller that passes a new function each render does not read again.
  const loader = useRef(load);
  useEffect(() => {
    loader.current = load;
  });

  useEffect(() => {
    let live = true;
    loader.current().then(
      (change) => {
        if (live) setRead({ state: 'ready', change });
      },
      (e: unknown) => {
        if (live) setRead({ state: 'failed', reason: errorMessage(e) });
      },
    );
    return () => {
      live = false;
    };
  }, [attempt]);

  const change = read.state === 'ready' ? read.change : undefined;
  return (
    <Dialog
      open
      size="lg"
      title={path}
      {...(change && { meta: `${CHANGE_KIND[change.kind].word}, ${change.summary}` })}
      onClose={onClose}
      footer={(requestClose) => <Button label="Close" onClick={requestClose} />}
    >
      {read.state === 'failed' && (
        <LoadFailedNotice
          what={`the change of ${path}`}
          reason={read.reason}
          onRetry={() => {
            setRead({ state: 'loading' });
            setAttempt((n) => n + 1);
          }}
        />
      )}
      {read.state === 'loading' && (
        <div aria-busy>
          <p className="hs-visually-hidden" role="status">
            Loading the change of {path}
          </p>
          {slow && [0.7, 0.5, 0.8, 0.4].map((w, i) => <Skeleton key={i} width={w} />)}
        </div>
      )}
      {read.state === 'ready' &&
        (change ? (
          <DiffView
            diff={change.patch ?? ''}
            label={`Changes to ${path}`}
            emptyText={
              change.kind === 'deleted'
                ? 'Deleted.'
                : 'No text to compare: the file is binary or larger than the diff limit.'
            }
          />
        ) : (
          <p>No change: the file is as the last commit records it.</p>
        ))}
    </Dialog>
  );
}
