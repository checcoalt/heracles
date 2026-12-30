import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import {
  Banner,
  Button,
  Dialog,
  FileDrop,
  focusFirstError,
  formatFull,
  RadioGroup,
  Skeleton,
  TextField,
  type DialogAction,
} from '../../../components';
import { errorMessage } from '../../../format/errorMessage';
import { useResource } from '../../../hooks/useResource';
import { useSubmit } from '../../../hooks/useSubmit';
import { LoadFailedNotice, StaleNotice } from '../../loading/LoadFailed';
import { RiskList, TypeToConfirm, type Removal } from './Confirm';
import { GitHubRepositoryFields, LocalRepositoryFields } from './RepositoryFields';
import {
  scenarioName,
  type ImportCalls,
  type LocalSource,
  type RemoteSource,
  type Replacement,
} from './repositories';
import { checkId, idFromName } from './identity';
import './dialogs.css';

/** A scenario a dialog of the Import menu brought in, and how. */
export interface ImportedScenario {
  id: string;
  name: string;
  how: 'imported' | 'replaced' | 'restored';
  /** The files of the archive left out of the scenario. */
  ignored?: readonly string[];
}

export interface ImportProps {
  open: boolean;
  onClose: () => void;
  taken: ReadonlySet<string>;
  onImported: (v: ImportedScenario) => void;
  calls: ImportCalls;
}

/** An import that may replace an existing scenario reads what the replaced one would lose. */
interface ReplaceProps {
  /** Reads what replacing (deleting) a scenario would lose. */
  inspect: (id: string) => Promise<Removal>;
}

/**
 * The id of an imported scenario, and what happens when it is taken. With `inspect`, the dialog
 * offers to replace it: it reads what the replaced scenario loses, lists it, and wants the id
 * typed. Without, a taken id is refused: the backend never overwrites there.
 */
function useImportId(taken: ReadonlySet<string>, inspect?: (id: string) => Promise<Removal>) {
  const [id, setIdRaw] = useState('');
  const [edited, setEdited] = useState(false);
  const [shown, setShown] = useState(false);
  const [replace, setReplaceRaw] = useState(false);
  const [typed, setTyped] = useState('');
  const [typedShown, setTypedShown] = useState(false);
  // What replacing the scenario would lose, or why that could not be read.
  const [{ removal, failure: removalError }, setAnswer] = useState<{ removal?: Removal; failure?: string }>(
    {},
  );
  // The newest question: the answer to an older one is dropped.
  const asked = useRef(0);
  /** Chooses whether to replace, forgetting what was read for the choice before. */
  const decide = (replacing: boolean) => {
    asked.current += 1;
    setReplaceRaw(replacing);
    setAnswer({});
  };
  /** Moves to another id: whether to replace is asked again. */
  const moveTo = (next: string) => {
    setIdRaw(next);
    setTyped('');
    decide(false);
  };
  const exists = taken.has(id);
  // Taken is not a format error: it offers to replace, or asks for another id.
  const problem = checkId(id, new Set());
  const takenError = inspect
    ? `${id} is already a scenario. Change the id, or choose Replace.`
    : `${id} is already a scenario. Choose another id.`;
  return {
    id,
    exists,
    canReplace: inspect !== undefined,
    replace,
    typed,
    setTyped,
    removal,
    removalError,
    setReplace: (v: boolean) => {
      decide(v);
      if (!v || !inspect) return;
      // Read when the user considers replacing it, and again when that was refused.
      const mine = asked.current;
      const answered = (given: { removal: Removal } | { failure: string }) => {
        if (asked.current === mine) setAnswer(given);
      };
      inspect(id).then(
        (r) => {
          answered({ removal: r });
        },
        (e: unknown) => {
          answered({ failure: errorMessage(e) });
        },
      );
    },
    suggest: (v: string) => {
      if (!edited) moveTo(idFromName(v));
    },
    setId: (v: string) => {
      setEdited(true);
      moveTo(v);
    },
    wellFormed: !problem,
    error: shown
      ? (problem ?? (exists && (!inspect || (typedShown && !replace)) ? takenError : undefined))
      : undefined,
    blur: () => {
      setShown(true);
    },
    typedError: typedShown && typed !== id ? `Type ${id} exactly, to confirm the replacement.` : undefined,
    validate: () => {
      setShown(true);
      setTypedShown(exists);
      if (problem) return false;
      if (!exists) return true;
      return inspect !== undefined && replace && typed === id && removal !== undefined && !removal.refusal;
    },
    /** The choice made last, which tells whether another came after it. */
    choice: () => asked.current,
    /** The confirmation the import carries when it replaces the scenario. */
    replacement: (): Replacement | undefined =>
      exists && replace && removal ? { revision: removal.revision } : undefined,
  };
}

type ImportId = ReturnType<typeof useImportId>;

/** The id field, and when the id is taken and may be replaced, the replace choice under it. */
function ImportIdField({ imp }: { imp: ImportId }) {
  return (
    <>
      <TextField
        label="Id"
        mono
        value={imp.id}
        hint="The imported scenario's folder name."
        error={imp.error}
        onChange={(e) => {
          imp.setId(e.target.value);
        }}
        onBlur={imp.blur}
      />
      {imp.exists && imp.wellFormed && imp.canReplace && (
        <>
          <RadioGroup
            legend={`${imp.id} is already a scenario`}
            options={[
              { value: 'rename', label: 'Import under another id', description: 'Change the id above.' },
              {
                value: 'replace',
                label: `Replace ${imp.id}`,
                description: 'The current scenario moves to the trash.',
              },
            ]}
            value={imp.replace ? 'replace' : 'rename'}
            onChange={(v) => {
              imp.setReplace(v === 'replace');
            }}
          />
          {imp.replace && imp.removalError && (
            <Banner
              tone="danger"
              title={`Could not read what replacing ${imp.id} would lose.`}
              actions={
                <Button
                  label="Retry"
                  size="sm"
                  onClick={() => {
                    imp.setReplace(true);
                  }}
                />
              }
            >
              {imp.removalError}
            </Banner>
          )}
          {imp.replace && !imp.removal && !imp.removalError && <Skeleton width={0.7} />}
          {imp.replace && imp.removal && (
            <>
              {imp.removal.refusal && (
                <Banner tone="warning" title={`${imp.id} cannot be replaced now.`}>
                  {imp.removal.refusal}
                </Banner>
              )}
              <RiskList
                risks={imp.removal.risks}
                empty="The current scenario has no unsaved or unpublished work."
              />
              <TypeToConfirm id={imp.id} value={imp.typed} error={imp.typedError} onChange={imp.setTyped} />
            </>
          )}
        </>
      )}
    </>
  );
}

/** What an import does: replacing a scenario destroys it. */
function importAction(imp: ImportId, submit: () => void, label = 'Import'): DialogAction {
  const replacing = imp.exists && imp.replace;
  return { label: replacing ? `Replace ${imp.id}` : label, danger: replacing, onClick: submit };
}

/** Why the last attempt failed, above the form. */
function Failure({ text, what }: { text: string | undefined; what: string }) {
  return text ? (
    <Banner tone="danger" live title={`The ${what} failed.`}>
      {text}
    </Banner>
  ) : null;
}

/** The archive's name without its extension. */
const archiveName = (file: File) => file.name.replace(/\.(tar\.gz|tgz)$/i, '');

/**
 * The upload running: `start` gives its signal, `cancel` aborts it, as leaving the dialog does. The signal
 * is made per upload, not once: a remount (React's dev double mount included) must not leave one that
 * starts out cancelled.
 */
function useCancellable(): { start: () => AbortSignal; cancel: () => void } {
  const running = useRef<AbortController | null>(null);
  const cancel = useCallback(() => {
    running.current?.abort();
  }, []);
  useEffect(() => cancel, [cancel]);
  const start = useCallback(() => {
    running.current = new AbortController();
    return running.current.signal;
  }, []);
  return { start, cancel };
}

/** Import an archive: one .tar.gz, uploaded with progress, under an id suggested by its name. */
export function ImportArchiveDialog({ open, onClose, taken, onImported, calls }: ImportProps) {
  const [file, setFile] = useState<File | null>(null);
  const [fileError, setFileError] = useState<string>();
  const [progress, setProgress] = useState<number>();
  const imp = useImportId(taken);
  const importing = useSubmit();
  const upload = useCancellable();

  const submit = async () => {
    const noFile = file ? undefined : 'Choose the archive to import.';
    setFileError(noFile);
    if (!imp.validate() || noFile || !file) {
      focusFirstError();
      return;
    }
    const signal = upload.start();
    let ignored: readonly string[] = [];
    await importing.run(
      async () => {
        setProgress(0);
        try {
          ignored = await calls.importArchive(file, imp.id, setProgress, signal);
        } catch (e) {
          // Cancelled is not failed: the form is back as it was.
          if (!signal.aborted) throw e;
        } finally {
          setProgress(undefined);
        }
      },
      () => {
        if (!signal.aborted) onImported({ id: imp.id, name: archiveName(file), how: 'imported', ignored });
      },
    );
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Import an archive"
      dirty={file !== null}
      busy={importing.busy}
      busyNote="Uploading and unpacking the archive."
      action={importAction(imp, () => void submit())}
    >
      <Failure text={importing.failure} what="import" />
      <FileDrop
        label="Archive"
        accept={['.tar.gz', '.tgz']}
        file={file}
        error={fileError}
        {...(progress === undefined ? {} : { progress, onCancel: upload.cancel })}
        onFile={(f) => {
          setFile(f);
          setFileError(undefined);
          if (f) imp.suggest(archiveName(f));
        }}
      />
      <ImportIdField imp={imp} />
    </Dialog>
  );
}

/** What the two imports from a repository differ in. */
interface FromRepositoryProps<S> extends Omit<ImportProps, 'calls'>, ReplaceProps {
  title: string;
  size?: 'lg';
  busyNote: string;
  /** The repository's own name, for a scenario that is its root folder. */
  repositoryName: (source: S) => string;
  importFrom: (source: S, id: string, replacement: Replacement | undefined) => Promise<void>;
  /** The fields that choose the source. */
  fields: (onChange: (source: S | undefined) => void) => ReactNode;
  /** What must come first, instead of the form. */
  gate?: ReactNode;
}

/** An import from a repository: a source, then the id, replacing the scenario of that id if asked. */
function FromRepositoryDialog<S extends { scenarioPath: string }>({
  open,
  onClose,
  taken,
  onImported,
  inspect,
  title,
  size,
  busyNote,
  repositoryName,
  importFrom,
  fields,
  gate,
}: FromRepositoryProps<S>) {
  const [source, setSource] = useState<S>();
  const [sourceError, setSourceError] = useState<string>();
  const imp = useImportId(taken, inspect);
  const importing = useSubmit();

  const pick = (s: S | undefined) => {
    setSource(s);
    setSourceError(undefined);
    if (s) imp.suggest(scenarioName(s.scenarioPath, repositoryName(s)));
  };
  const submit = async () => {
    setSourceError(source ? undefined : 'Find the repository and pick a scenario first.');
    if (!imp.validate() || !source) {
      focusFirstError();
      return;
    }
    const replacement = imp.replacement();
    const choice = imp.choice();
    await importing.run(
      async () => {
        try {
          await importFrom(source, imp.id, replacement);
        } catch (e) {
          // The scenario to replace may have changed since it was read
          if (replacement && imp.choice() === choice) imp.setReplace(true);
          throw e;
        }
      },
      () => {
        onImported({
          id: imp.id,
          name: scenarioName(source.scenarioPath, imp.id),
          how: replacement ? 'replaced' : 'imported',
        });
      },
    );
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={title}
      {...(size && { size })}
      dirty={source !== undefined}
      busy={importing.busy}
      busyNote={busyNote}
      cancel="Cancel"
      action={gate ? undefined : importAction(imp, () => void submit())}
    >
      {gate ?? (
        <>
          <Failure text={importing.failure} what="import" />
          {sourceError && (
            <Banner tone="warning" live title="No scenario chosen yet.">
              {sourceError}
            </Banner>
          )}
          {fields(pick)}
          {source && <ImportIdField imp={imp} />}
        </>
      )}
    </Dialog>
  );
}

/** Import from a Git repository on the backend's machine: path and branch, then the scenario in it. */
export function ImportRepositoryDialog({ calls, ...props }: ImportProps & ReplaceProps) {
  return (
    <FromRepositoryDialog<LocalSource>
      {...props}
      title="Import from a Git repository"
      busyNote="Copying the scenario and its history out of the repository."
      repositoryName={(s) => s.path.split('/').pop() ?? ''}
      importFrom={calls.importLocal}
      fields={(onChange) => <LocalRepositoryFields mode="import" browse={calls.browse} onChange={onChange} />}
    />
  );
}

/** Import from GitHub: a repository the account can read, a branch, then the scenario. */
export function ImportGitHubDialog({
  calls,
  signedIn,
  onSignIn,
  ...props
}: ImportProps & ReplaceProps & { signedIn: boolean; onSignIn?: () => void }) {
  return (
    <FromRepositoryDialog<RemoteSource>
      {...props}
      title="Import from GitHub"
      size="lg"
      busyNote="Fetching the branch's history and copying the scenario."
      repositoryName={(s) => s.name}
      importFrom={calls.importGitHub}
      fields={(onChange) => (
        <GitHubRepositoryFields mode="import" browse={calls.browse} onChange={onChange} />
      )}
      {...(!signedIn && {
        gate: (
          <Banner
            tone="info"
            title="Connect a GitHub account first"
            actions={<Button label="Connect GitHub account" variant="primary" onClick={onSignIn} />}
          >
            Heracles reads repositories once you sign in with its GitHub App. It reads the repositories you
            grant it, nothing else.
          </Banner>
        ),
      })}
    />
  );
}

/**
 * Restore a deleted scenario from the trash, whole, under a free id; or remove it from there for
 * good, which asks once more.
 */
export function RestoreDialog({ open, onClose, taken, onImported, calls }: ImportProps) {
  const list = useResource(calls.trash);
  const [picked, setPicked] = useState('');
  // The entry whose deletion the user asked for: the confirmation is about it, whatever is chosen.
  const [asked, setAsked] = useState<string>();
  // The action run last, which a failure is about.
  const [action, setAction] = useState<'restore' | 'deletion'>('restore');
  const imp = useImportId(taken);
  const importing = useSubmit();
  const chosen = list.data?.find((t) => t.name === picked) ?? list.data?.[0];
  const purging = list.data?.find((t) => t.name === asked);
  const empty = list.data?.length === 0;
  const suggest = imp.suggest;
  const scenario = chosen?.scenario;

  useEffect(() => {
    if (scenario) suggest(scenario);
    // Only another choice changes the suggestion; `suggest` changes with every keystroke.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [scenario]);

  const restore = async () => {
    if (!chosen || !imp.validate()) {
      focusFirstError();
      return;
    }
    setAction('restore');
    await importing.run(
      () => calls.restore(chosen.name, imp.id),
      () => {
        onImported({ id: imp.id, name: imp.id, how: 'restored' });
      },
    );
  };
  const purge = async (name: string) => {
    setAction('deletion');
    await importing.run(
      async () => {
        try {
          await calls.purge(name);
        } catch (e) {
          // What a failed deletion left is out of the trash.
          list.reload();
          throw e;
        }
      },
      () => {
        setAsked(undefined);
        list.setData((l) => l?.filter((t) => t.name !== name));
      },
    );
  };
  const restoring = importAction(imp, () => void restore(), 'Restore');
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Restore a deleted scenario"
      busy={importing.busy}
      busyNote={action === 'deletion' ? 'Deleting it for good.' : 'Restoring the scenario.'}
      footer={
        empty ? (
          // The buttons of the last one went away with the focus: this one takes it
          (close) => <Button label="Close" autoFocus onClick={close} />
        ) : !chosen ? undefined : purging ? (
          <>
            <Button
              label="Keep it"
              onClick={() => {
                setAsked(undefined);
              }}
            />
            <Button
              label="Delete permanently"
              variant="danger"
              busy={importing.busy}
              onClick={() => void purge(purging.name)}
            />
          </>
        ) : (
          (close) => (
            <>
              <Button
                label="Delete permanently"
                variant="ghost"
                onClick={() => {
                  importing.clear();
                  setAsked(chosen.name);
                }}
              />
              <Button label="Cancel" onClick={close} />
              <Button
                label={restoring.label}
                variant={restoring.danger ? 'danger' : 'primary'}
                busy={importing.busy}
                onClick={restoring.onClick}
              />
            </>
          )
        )
      }
    >
      <Failure text={importing.failure} what={action} />
      {list.status === 'failed' && (
        <LoadFailedNotice what="the deleted scenarios" reason={list.failure} onRetry={list.reload} />
      )}
      {list.stale && (
        <StaleNotice
          what="the deleted scenarios"
          {...list.stale}
          refreshing={list.refreshing}
          onRetry={list.reload}
        />
      )}
      {list.status === 'loading' && <Skeleton width={0.8} />}
      {empty && <p>The trash is empty.</p>}
      {purging && (
        <Banner tone="warning" title={`Delete ${purging.scenario} permanently?`}>
          {`Deleted ${formatFull(purging.deletedAt)}. Its files, passwords, local history and recorded runs cannot be brought back.`}
        </Banner>
      )}
      {chosen && !purging && (
        <>
          <RadioGroup
            legend="Deleted scenario"
            options={(list.data ?? []).map((t) => ({
              value: t.name,
              label: t.scenario,
              description: `Deleted ${formatFull(t.deletedAt)}`,
            }))}
            value={chosen.name}
            onChange={setPicked}
          />
          <ImportIdField imp={imp} />
        </>
      )}
    </Dialog>
  );
}
