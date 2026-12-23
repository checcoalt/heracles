import { Button, Dialog, DiffView, Skeleton } from '../../../components';
import { LoadFailedNotice } from '../../../features/loading/LoadFailed';
import { useResource } from '../../../hooks/useResource';
import { useSlow } from '../../../hooks/useSlow';
import type { VcsChange } from './types';
import { CHANGE_KIND } from './vcsText';

export interface FileChangeDialogProps {
  /** The file, as the Files panel names it. */
  path: string;
  /** Reads its change against the branch's last commit (DiffFile); undefined when there is none.
   *  A new function reads again. */
  load: () => Promise<VcsChange | undefined>;
  onClose: () => void;
}

/**
 * One file's change since the branch's last commit, opened from its Git letter in the Files
 * panel: the diff, or why there is no text to compare, or that the file is as committed.
 */
export function FileChangeDialog({ path, load, onClose }: FileChangeDialogProps) {
  const read = useResource(load);
  const slow = useSlow(read.status === 'loading');
  const change = read.data;
  return (
    <Dialog
      open
      size="lg"
      title={path}
      {...(change && { meta: `${CHANGE_KIND[change.kind].word}, ${change.summary}` })}
      onClose={onClose}
      footer={(requestClose) => <Button label="Close" onClick={requestClose} />}
    >
      {read.status === 'failed' && (
        <LoadFailedNotice what={`the change of ${path}`} reason={read.failure} onRetry={read.reload} />
      )}
      {read.status === 'loading' && (
        <div aria-busy>
          <p className="hs-visually-hidden" role="status">
            Loading the change of {path}
          </p>
          {slow && [0.7, 0.5, 0.8, 0.4].map((w, i) => <Skeleton key={i} width={w} />)}
        </div>
      )}
      {read.status === 'ready' &&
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
