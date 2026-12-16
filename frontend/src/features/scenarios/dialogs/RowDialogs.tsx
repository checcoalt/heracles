import { useCallback, useEffect, useState } from 'react';
import {
  Banner,
  Button,
  Checkbox,
  Dialog,
  Drawer,
  focusFirstError,
  IconPicker,
  Identifier,
  LogView,
  logText,
  Progress,
  Textarea,
  TextField,
} from '../../../components';
import { CopyIcon, DownloadIcon } from '../../../icons';
import type { DeployLog, ScenarioSummary } from '../types';
import { useResource } from '../../../hooks/useResource';
import { LoadFailed } from '../../loading/LoadFailed';
import { RiskList, TypeToConfirm, type Removal } from './Confirm';
import { useNameAndId } from './identity';
import './dialogs.css';
import { errorMessage } from '../../../format/errorMessage';
import { NameAndIdFields } from './NameAndIdFields';

interface RowDialogProps {
  open: boolean;
  onClose: () => void;
  scenario: ScenarioSummary;
}

/** Edit details: description and icon; the id and the name are shown, never edited. */
export function EditDetailsDialog({
  open,
  onClose,
  scenario,
  iconId,
  onSaved,
}: RowDialogProps & {
  iconId: string;
  /** Saves the details; a rejection is shown in the dialog. */
  onSaved: (v: { name: string; description: string; icon: string }) => Promise<void>;
}) {
  const { name } = scenario;
  const [description, setDescription] = useState(scenario.description ?? '');
  const [icon, setIcon] = useState(iconId);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const dirty = description !== (scenario.description ?? '') || icon !== iconId;

  const save = async () => {
    setBusy(true);
    setFailure(undefined);
    try {
      await onSaved({ name, description, icon });
    } catch (e) {
      setFailure(errorMessage(e));
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Edit ${scenario.name}`}
      size="md"
      dirty={dirty}
      dirtyName={scenario.name}
      busy={busy}
      busyNote="Saving the details."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={close} />
          <Button label="Save details" variant="primary" busy={busy} onClick={() => void save()} />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title={`Could not save the details of ${scenario.name}`} live>
          {failure}
        </Banner>
      )}
      <TextField label="Name" value={name} readOnly hint="A scenario keeps the name it was created with." />
      <div className="hs-field">
        <span className="hs-field__label">Id</span>
        <Identifier value={scenario.id} />
        <p className="hs-field__hint">
          The folder name; it never changes. Duplicate the scenario for a new id.
        </p>
      </div>
      <Textarea
        label="Description"
        optional
        value={description}
        limit={280}
        onChange={(e) => {
          setDescription(e.target.value);
        }}
      />
      <IconPicker label="Icon" value={icon} onChange={setIcon} />
    </Dialog>
  );
}

/** Duplicate: a new name and id, prefilled from the original. */
export function DuplicateDialog({
  open,
  onClose,
  scenario,
  taken,
  onDuplicated,
}: RowDialogProps & {
  taken: ReadonlySet<string>;
  onDuplicated: (v: { id: string; name: string }) => Promise<void>;
}) {
  const ident = useNameAndId(taken, `${scenario.name} copy`);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const submit = async () => {
    if (!ident.validate()) {
      focusFirstError();
      return;
    }
    setBusy(true);
    setFailure(undefined);
    try {
      await onDuplicated({ id: ident.id, name: ident.name.trim() });
    } catch (e) {
      setFailure(errorMessage(e));
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Duplicate ${scenario.name}`}
      size="sm"
      busy={busy}
      busyNote="Copying the scenario."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={close} />
          <Button label="Duplicate" variant="primary" busy={busy} onClick={() => void submit()} />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title={`Could not duplicate ${scenario.name}`} live>
          {failure}
        </Banner>
      )}
      <p className="sc-dialog-text">
        Copies the topology, files and node settings. Runs, captures and the Git history stay with the
        original.
      </p>
      <NameAndIdFields ident={ident} idHint="The new scenario's folder name." />
    </Dialog>
  );
}

/** Export: an archive, with secrets left out unless asked. */
export function ExportDialog({
  open,
  onClose,
  scenario,
  onExported,
}: RowDialogProps & {
  /** Downloads the archive, with the secrets only when asked. */
  onExported: (file: string, includeSecrets: boolean) => Promise<void>;
}) {
  const [secrets, setSecrets] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const file = `${scenario.id}.tar.gz`;
  const submit = async () => {
    setBusy(true);
    setFailure(undefined);
    try {
      await onExported(file, secrets);
    } catch (e) {
      setFailure(errorMessage(e));
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Export ${scenario.name}`}
      size="sm"
      busy={busy}
      busyNote={`Packing ${file}.`}
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={close} />
          <Button label="Export" variant="primary" busy={busy} onClick={() => void submit()} />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title={`Could not export ${scenario.name}`} live>
          {failure}
        </Banner>
      )}
      <p className="sc-dialog-text">
        Downloads <Identifier value={file} copy={false} /> with the topology, files and node settings.
      </p>
      <Checkbox
        label="Include secrets"
        description="Passwords, keys and tokens set in the scenario go into the archive in clear. Anyone with the file can read them."
        checked={secrets}
        onChange={(e) => {
          setSecrets(e.target.checked);
        }}
      />
      {secrets && (
        <Banner tone="warning" title="The archive will hold secrets">
          Share it only over a channel you trust, and delete copies you no longer need.
        </Banner>
      )}
    </Dialog>
  );
}

/** Delete: what is lost first, then the id typed to confirm; a recovery archive is kept. */
export function DeleteDialog({
  open,
  onClose,
  scenario,
  inspect,
  onDeleted,
  onRelease,
}: RowDialogProps & {
  /** Reads what the delete would lose, with the token that confirms that state. */
  inspect: (id: string) => Promise<Removal>;
  /** Deletes the scenario in the state inspected; a rejection is shown in the dialog. */
  onDeleted: (confirmed: Removal) => Promise<void>;
  /** Releases the editing sessions that no longer answer; the dialog then checks again. */
  onRelease?: (sessions: NonNullable<Removal['release']>) => Promise<void>;
}) {
  const [removal, setRemoval] = useState<Removal | null>(null);
  const risks = removal?.risks ?? null;
  const [typed, setTyped] = useState('');
  const [typedError, setTypedError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  // Counts the checks: a release asks for a new one.
  const [checks, setChecks] = useState(0);
  const [releasing, setReleasing] = useState(false);

  useEffect(() => {
    // The page mounts this dialog only while it is open, so the state starts fresh each time.
    if (!open) return;
    let live = true;
    inspect(scenario.id).then(
      (r) => {
        if (live) setRemoval(r);
      },
      (e: unknown) => {
        if (live) setFailure(errorMessage(e));
      },
    );
    return () => {
      live = false;
    };
  }, [open, scenario.id, inspect, checks]);

  const release = async (sessions: NonNullable<Removal['release']>) => {
    if (!onRelease) return;
    setReleasing(true);
    setFailure(undefined);
    try {
      await onRelease(sessions);
      setRemoval(null);
      setChecks((n) => n + 1);
    } catch (e) {
      setFailure(errorMessage(e));
    } finally {
      setReleasing(false);
    }
  };

  const running = ['starting', 'running', 'pausing', 'paused'].includes(scenario.phase);
  const submit = async () => {
    if (typed !== scenario.id) {
      setTypedError(`Type ${scenario.id} exactly, to confirm you mean this scenario.`);
      focusFirstError();
      return;
    }
    if (!removal) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await onDeleted(removal);
    } catch (e) {
      setFailure(errorMessage(e));
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Delete ${scenario.name}?`}
      size="md"
      busy={busy}
      busyNote="Deleting and keeping a recovery archive."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" data-autofocus onClick={close} />
          {/* A delete the backend would refuse is not offered: the reason is in the dialog. */}
          {!removal?.refusal && (
            <Button
              label="Delete scenario"
              variant="danger"
              busy={busy || (risks === null && !failure)}
              onClick={() => void submit()}
            />
          )}
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title={`Could not delete ${scenario.name}`} live>
          {failure}
        </Banner>
      )}
      {running && (
        <Banner tone="warning" title={`${scenario.name} is ${scenario.phase}`}>
          Deleting stops it first; its running state is lost.
        </Banner>
      )}
      {removal?.refusal && (
        <Banner
          tone="danger"
          title="This scenario cannot be deleted now"
          {...(removal.release &&
            onRelease && {
              actions: (
                <Button
                  label="Release"
                  size="sm"
                  busy={releasing}
                  onClick={() => {
                    if (removal.release) void release(removal.release);
                  }}
                />
              ),
            })}
        >
          {removal.refusal}
        </Banner>
      )}
      {risks === null ? (
        !failure && <Progress label="Checking what would be lost" />
      ) : (
        <>
          <p className="sc-dialog-text">What is lost with it:</p>
          <RiskList
            risks={risks}
            empty="Nothing beyond the scenario itself: no unsaved or unpublished work."
          />
        </>
      )}
      <p className="sc-dialog-text">
        A recovery archive is kept in{' '}
        <Identifier value={`~/.heracles/recoveries/${scenario.id}`} copy={false} />; restore it from Import.
      </p>
      <TypeToConfirm
        id={scenario.id}
        value={typed}
        error={typedError}
        onChange={(v) => {
          setTyped(v);
          if (v === scenario.id) setTypedError(undefined);
        }}
      />
    </Dialog>
  );
}

/** Stop: one sentence on what is lost, Cancel focused. */
export function StopDialog({
  open,
  onClose,
  scenario,
  onStopped,
}: RowDialogProps & { onStopped: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const submit = async () => {
    setBusy(true);
    setFailure(undefined);
    try {
      await onStopped();
    } catch (e) {
      setFailure(errorMessage(e));
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Stop ${scenario.name}?`}
      size="sm"
      busy={busy}
      busyNote="Stopping the nodes."
      footer={(close) => (
        <>
          <Button label="Keep running" variant="ghost" data-autofocus onClick={close} />
          <Button label="Stop scenario" variant="danger" busy={busy} onClick={() => void submit()} />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title={`Could not stop ${scenario.name}`} live>
          {failure}
        </Banner>
      )}
      <p className="sc-dialog-text">
        Every node stops and its running state is lost: processes, open captures and values held in memory.
        The scenario's files do not change, and you can deploy it again.
      </p>
    </Dialog>
  );
}

/** The deploy log in a drawer, read when it opens, with Download and Copy. */
export function LogDrawer({
  open,
  onClose,
  scenario,
  load,
  onDownload,
  onCopied,
}: RowDialogProps & {
  /** Reads a scenario's log of its latest build or deploy; undefined before the first. */
  load: (id: string) => Promise<DeployLog | undefined>;
  /** Saves the log as the backend wrote it. */
  onDownload: (log: DeployLog) => void;
  onCopied: () => void;
}) {
  const { id } = scenario;
  const read = useCallback(() => load(id), [load, id]);
  const log = useResource(read);
  const data = log.data;
  return (
    <Drawer
      open={open}
      onClose={onClose}
      title={`Deploy log of ${scenario.name}`}
      meta={scenario.failure}
      footer={
        <>
          <Button
            label="Copy"
            icon={CopyIcon}
            {...(data ? {} : { disabledReason: 'There is no log to copy.' })}
            onClick={() => {
              if (!data) return;
              void navigator.clipboard.writeText(logText(data.lines));
              onCopied();
            }}
          />
          <Button
            label="Download log"
            icon={DownloadIcon}
            variant="primary"
            {...(data ? {} : { disabledReason: 'There is no log to download.' })}
            onClick={() => {
              if (data) onDownload(data);
            }}
          />
        </>
      }
    >
      {log.status === 'loading' ? (
        <Progress label="Reading the deploy log" />
      ) : log.status === 'failed' ? (
        <LoadFailed what="the deploy log" reason={log.failure} onRetry={log.reload} />
      ) : data ? (
        <div className="sc-log">
          <LogView label="deploy.log" lines={data.lines} />
        </div>
      ) : (
        <p className="sc-dialog-text">
          {scenario.name} has no deploy log yet: it is written by the next build or deploy.
        </p>
      )}
    </Drawer>
  );
}
