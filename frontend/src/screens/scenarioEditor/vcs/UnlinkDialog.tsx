import { Banner, Button, Dialog, Progress } from '../../../components';
import { useResource } from '../../../hooks/useResource';
import { useSubmit } from '../../../hooks/useSubmit';
import type { UnlinkCheck } from './types';

export interface UnlinkDialogProps {
  /** Reads what the repository holds that nothing else does (InspectRemoval). */
  inspect: () => Promise<UnlinkCheck>;
  onCancel: () => void;
  /** Unlinks the scenario at the revision checked; a rejection is shown in the dialog. */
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
  return (
    <Dialog
      open
      size="sm"
      title="Unlink from the repository?"
      busy={busy}
      busyNote="Unlinking"
      onClose={onCancel}
      footer={(close) => (
        <>
          <Button label="Cancel" data-autofocus onClick={close} />
          {found && !found.refusal && (
            <Button
              label="Unlink"
              variant="danger"
              busy={busy}
              onClick={() => void run(() => onUnlink(found.revision))}
            />
          )}
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title="Could not unlink the scenario." live>
          {failure}
        </Banner>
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
