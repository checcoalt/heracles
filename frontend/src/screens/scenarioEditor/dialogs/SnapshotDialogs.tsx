import { useState } from 'react';
import {
  Button,
  Dialog,
  EmptyState,
  RadioGroup,
  RelativeTime,
  TextField,
  focusFirstError,
} from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { SnapshotIcon, SpinnerIcon } from '../../../icons';
import { newestFirst, nextSnapshotName, snapshotNameError, type Snapshot } from './snapshots';
import './dialogs.css';

const LIFETIME = 'Snapshots last until the node stops: a restart or a redeploy clears them.';

interface SnapshotListProps {
  node: string;
  /** Undefined while the backend has not answered. */
  snapshots: readonly Snapshot[] | undefined;
}

/** The VM's snapshots, newest first, or a loading line. */
function SnapshotList({ node, snapshots }: SnapshotListProps) {
  if (!snapshots)
    return (
      <p className="sc-dlg__loading" role="status">
        <SpinnerIcon className="hs-icon hs-spinner" aria-hidden />
        Loading snapshots
      </p>
    );
  if (snapshots.length === 0) return null;
  return (
    <>
      <h3 className="sc-dlg__sub">Snapshots of {node}</h3>
      <ul className="sc-dlg__snaps">
        {newestFirst(snapshots).map((s) => (
          <li key={s.name}>
            <span className="sc-dlg__mono">{s.name}</span>
            <span className="sc-dlg__dim">
              <RelativeTime value={s.taken} />, {formatBytes(s.sizeBytes)}
            </span>
          </li>
        ))}
      </ul>
    </>
  );
}

export interface SnapshotDialogProps {
  node: string;
  snapshots: readonly Snapshot[] | undefined;
  /** Takes the snapshot; rejects with the backend's reason. */
  onTake: (name: string) => Promise<void>;
  onClose: () => void;
}

/** Takes a snapshot of a running VM; an existing name is warned about, not refused. */
export function SnapshotDialog({ node, snapshots, onTake, onClose }: SnapshotDialogProps) {
  // The list may arrive after the dialog opens: the default follows it until the user types.
  const [typed, setTyped] = useState<string>();
  const name = typed ?? nextSnapshotName(snapshots ?? []);
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const error = failure ?? (touched ? snapshotNameError(name) : undefined);
  const existing = snapshots?.find((s) => s.name === name);

  const take = async () => {
    setTouched(true);
    if (snapshotNameError(name)) {
      focusFirstError();
      return;
    }
    setBusy(true);
    try {
      await onTake(name);
      onClose();
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };

  return (
    <Dialog
      open
      size="sm"
      title={`Snapshot ${node}`}
      busy={busy}
      busyNote={`Taking the snapshot ${name}`}
      onClose={onClose}
      footer={(requestClose) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={requestClose} />
          <Button
            label="Take snapshot"
            variant="primary"
            busy={busy}
            {...(!snapshots && { disabledReason: 'Wait for the list of snapshots.' })}
            onClick={() => void take()}
          />
        </>
      )}
    >
      <p className="sc-dlg__text">
        Saves the VM as it is now: memory, disk and devices. The scenario keeps running. {LIFETIME}
      </p>
      <TextField
        label="Name"
        mono
        value={name}
        onChange={(e) => {
          setTyped(e.target.value.trim());
          setFailure(undefined);
        }}
        onBlur={() => {
          setTouched(true);
        }}
        error={error}
        {...(existing && !error ? { hint: 'Replaces the snapshot with the same name.' } : {})}
      />
      <SnapshotList node={node} snapshots={snapshots} />
    </Dialog>
  );
}

export interface RestoreDialogProps {
  node: string;
  snapshots: readonly Snapshot[] | undefined;
  onRestore: (name: string) => Promise<void>;
  /** With no snapshots: take one instead. */
  onTakeSnapshot: () => void;
  onClose: () => void;
}

/** Restores a running VM to one of its snapshots, the latest chosen. */
export function RestoreDialog({ node, snapshots, onRestore, onTakeSnapshot, onClose }: RestoreDialogProps) {
  const list = snapshots ? newestFirst(snapshots) : undefined;
  const [chosen, setChosen] = useState<string>();
  const value = chosen ?? list?.[0]?.name ?? '';
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();

  const restore = async () => {
    setBusy(true);
    try {
      await onRestore(value);
      onClose();
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };

  const empty = list?.length === 0;
  return (
    <Dialog
      open
      size="sm"
      title={`Restore ${node}`}
      busy={busy}
      busyNote={`Restoring ${value}`}
      onClose={onClose}
      footer={(requestClose) =>
        empty ? (
          <>
            <Button label="Close" variant="ghost" onClick={requestClose} />
            <Button label="Take snapshot" variant="primary" onClick={onTakeSnapshot} />
          </>
        ) : (
          <>
            <Button label="Cancel" variant="ghost" onClick={requestClose} />
            <Button
              label="Restore"
              variant="danger"
              busy={busy}
              {...(list ? {} : { disabledReason: 'Waiting for the list of snapshots.' })}
              onClick={() => void restore()}
            />
          </>
        )
      }
    >
      {empty ? (
        <EmptyState icon={SnapshotIcon} title="No snapshots yet" compact>
          Take one to come back to this moment later. {LIFETIME}
        </EmptyState>
      ) : (
        <>
          <p className="sc-dlg__text">
            The VM goes back to the moment of the snapshot. What changed in it since is lost; the other nodes
            keep running.
          </p>
          {list ? (
            <RadioGroup
              legend="Snapshot"
              value={value}
              onChange={setChosen}
              error={failure}
              options={list.map((s) => ({
                value: s.name,
                label: s.name,
                description: `${formatBytes(s.sizeBytes)}, taken ${s.taken.toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' })}`,
              }))}
            />
          ) : (
            <SnapshotList node={node} snapshots={undefined} />
          )}
        </>
      )}
    </Dialog>
  );
}
