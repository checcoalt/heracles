import { useState } from 'react';
import { Banner, Button, Dialog } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { counted, startedText, totalBytes } from '../runs';
import type { ObservedRun } from '../types';
import { errorMessage } from '../../../format/errorMessage';

/** How many runs a list names before it says "and N more". */
const LISTED = 5;

export interface DeleteRunsDialogProps {
  open: boolean;
  onClose: () => void;
  /** The runs asked for, recording or not. */
  runs: readonly ObservedRun[];
  /** The scenario's name, for the list. */
  nameOf: (scenarioId: string) => string;
  /** Deletes the runs that can go; a rejection keeps the dialog open with the reason. */
  onConfirm: (deletable: readonly ObservedRun[]) => Promise<void>;
}

/** "SWaT Stage 1, 13 Dec 2026, 10:14, 10.0 GiB". */
function line(r: ObservedRun, nameOf: (id: string) => string): string {
  return `${nameOf(r.scenarioId)}, ${startedText(r)}, ${formatBytes(r.sizeBytes)}`;
}

/** Runs and their size, the first few by name. */
export function RunList({ runs, nameOf }: { runs: readonly ObservedRun[]; nameOf: (id: string) => string }) {
  const more = runs.length - LISTED;
  return (
    <ul className="sc-runs-list">
      {runs.slice(0, LISTED).map((r) => (
        <li key={`${r.scenarioId}/${r.runId}`}>{line(r, nameOf)}</li>
      ))}
      {more > 0 && <li>{`and ${counted(more, 'more run')}`}</li>}
    </ul>
  );
}

/**
 * Delete one run or a selection. A run still recording is never deleted: the dialog names it with
 * the reason and deletes the rest, so a mixed selection never fails as a whole.
 */
export function DeleteRunsDialog({ open, onClose, runs, nameOf, onConfirm }: DeleteRunsDialogProps) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const deletable = runs.filter((r) => !r.inProgress);
  const kept = runs.filter((r) => r.inProgress);
  const what = counted(deletable.length, 'run');

  const confirm = async () => {
    setBusy(true);
    setError('');
    try {
      await onConfirm(deletable);
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      busy={busy}
      busyNote="Deleting the runs."
      title={deletable.length > 0 ? `Delete ${what}?` : 'A recording run cannot be deleted'}
      footer={(close) =>
        deletable.length > 0 ? (
          <>
            <Button label="Cancel" variant="ghost" data-autofocus onClick={close} />
            <Button
              label={`Delete ${what}`}
              variant="danger"
              busy={busy}
              onClick={() => {
                void confirm();
              }}
            />
          </>
        ) : (
          <Button label="Close" variant="primary" data-autofocus onClick={close} />
        )
      }
    >
      {error && (
        <Banner tone="danger" live title="Nothing was deleted.">
          {error}
        </Banner>
      )}
      {deletable.length > 0 && (
        <>
          <p className="sc-runs-text">{`${what} and ${formatBytes(totalBytes(deletable))} of recorded files go:`}</p>
          <RunList runs={deletable} nameOf={nameOf} />
        </>
      )}
      {kept.length > 0 && (
        <Banner title={`${counted(kept.length, 'run')} ${kept.length === 1 ? 'stays' : 'stay'}.`}>
          {`${kept.map((r) => line(r, nameOf)).join('; ')}: still recording. Stop the scenario to delete it.`}
        </Banner>
      )}
      {deletable.length > 0 && <p className="sc-runs-text sc-runs-sub">This cannot be undone.</p>}
    </Dialog>
  );
}
