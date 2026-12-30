import { Banner, Dialog, Progress } from '../../../components';
import { StaleNotice } from '../../../features/loading/LoadFailed';
import { useResource } from '../../../hooks/useResource';
import { useSubmit } from '../../../hooks/useSubmit';
import type { UnlinkCheck } from './types';

export interface UnlinkDialogProps {
  /** Reads what the repository holds that nothing else does (InspectRemoval). */
  inspect: () => Promise<UnlinkCheck>;
  onCancel: () => void;
  /** Unlinks the scenario at the revision checked; a rejection is shown in the dialog, which checks again. */
  onUnlink: (revision: string) => Promise<void> | void;
}

/**
 * The one confirmation of an unlink: what stays, where the history goes, and whether some commits
 * exist only here.
 */
export function UnlinkDialog({ inspect, onCancel, onUnlink }: UnlinkDialogProps) {
  const check = useResource(inspect);
  const found = check.data;
  const { busy, failure: refused, run } = useSubmit();
  const failure = refused ?? check.failure;
  const unlink = async (revision: string) => {
    try {
      await onUnlink(revision);
    } catch (e) {
      // The sources may have changed since the check
      check.reload();
      throw e;
    }
  };
  return (
    <Dialog
      open
      size="sm"
      title="Unlink from the repository?"
      busy={busy}
      busyNote="Unlinking"
      onClose={onCancel}
      cancel="Cancel"
      action={
        found && !found.refusal
          ? {
              label: 'Unlink',
              danger: true,
              disabledReason: check.refreshing ? 'Checking the commits again.' : undefined,
              onClick: () => void run(() => unlink(found.revision)),
            }
          : undefined
      }
    >
      {failure && (
        <Banner tone="danger" title="Could not unlink the scenario." live>
          {failure}
        </Banner>
      )}
      {check.stale && (
        <StaleNotice what="the check" {...check.stale} refreshing={check.refreshing} onRetry={check.reload} />
      )}
      <p>
        The scenario keeps its files, passwords and recorded runs, also while it is deployed. Its branches and
        history leave it: the scenario as it is, still linked, goes to the trash. Restore it from Import on
        the Scenarios page.
      </p>
      {check.status === 'loading' && <Progress label="Checking the commits" />}
      {found?.refusal && (
        <Banner tone="danger" title="This scenario cannot be unlinked now">
          {found.refusal}
        </Banner>
      )}
      {found &&
        !found.damaged &&
        (found.onlyHere.length > 0 ? (
          <Banner tone="warning" title="These commits exist only here">
            <ul>
              {found.onlyHere.map((branch) => (
                <li key={branch}>{branch}</li>
              ))}
            </ul>
          </Banner>
        ) : (
          <p>No commit exists only here.</p>
        ))}
    </Dialog>
  );
}
