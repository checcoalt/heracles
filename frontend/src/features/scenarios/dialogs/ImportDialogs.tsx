import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Dialog,
  FileDrop,
  focusFirstError,
  formatRelative,
  RadioGroup,
  Skeleton,
  TextField,
} from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { errorMessage } from '../../../format/errorMessage';
import { RiskList, TypeToConfirm, type Removal } from './Confirm';
import { GitHubRepositoryFields, LocalRepositoryFields } from './RepositoryFields';
import {
  scenarioName,
  type ImportCalls,
  type LocalSource,
  type RecoveryArchive,
  type RemoteSource,
  type Replacement,
} from './repositories';
import { checkId, idFromName } from './identity';
import './dialogs.css';

export interface ImportProps {
  open: boolean;
  onClose: () => void;
  taken: ReadonlySet<string>;
  onImported: (v: { id: string; name: string; replaced: boolean }) => void;
  calls: ImportCalls;
}

/** An import that may replace an existing scenario reads what the replaced one would lose. */
interface ReplaceProps {
  /** Reads what replacing (deleting) a scenario would lose, and the token that confirms it. */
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
  const [removal, setRemoval] = useState<Removal>();
  const [removalError, setRemovalError] = useState<string>();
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
      setReplaceRaw(v);
      setRemoval(undefined);
      setRemovalError(undefined);
      if (!v || !inspect) return;
      // What the replaced scenario would lose, read when the user considers replacing it.
      inspect(id).then(setRemoval, (e: unknown) => {
        setRemovalError(errorMessage(e));
      });
    },
    suggest: (v: string) => {
      if (!edited) setIdRaw(idFromName(v));
    },
    setId: (v: string) => {
      setIdRaw(v);
      setEdited(true);
      setReplaceRaw(false);
      setRemoval(undefined);
      setTyped('');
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
    /** The confirmation the import carries when it replaces the scenario. */
    replacement: (): Replacement | undefined =>
      exists && replace && removal ? { token: removal.token, revision: removal.revision } : undefined,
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
                description: 'The current scenario is deleted first; a recovery archive is kept.',
              },
            ]}
            value={imp.replace ? 'replace' : 'rename'}
            onChange={(v) => {
              imp.setReplace(v === 'replace');
            }}
          />
          {imp.replace && imp.removalError && (
            <Banner tone="danger" title={`Could not read what replacing ${imp.id} would lose.`}>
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

function footer(busy: boolean, imp: ImportId, submit: () => void, label = 'Import') {
  const replacing = imp.exists && imp.replace;
  return (close: () => void) => (
    <>
      <Button label="Cancel" variant="ghost" onClick={close} />
      <Button
        label={replacing ? `Replace ${imp.id}` : label}
        variant={replacing ? 'danger' : 'primary'}
        busy={busy}
        onClick={submit}
      />
    </>
  );
}

/** Why the last attempt failed, above the form. */
function Failure({ text, what }: { text: string | undefined; what: string }) {
  return text ? (
    <Banner tone="danger" live title={`The ${what} failed.`}>
      {text}
    </Banner>
  ) : null;
}

/**
 * Runs an import with the dialog busy, then reports it; a refusal stays in the dialog with the
 * backend's reason.
 */
function useImporting() {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  return {
    busy,
    failure,
    run: async (work: () => Promise<void>, done: () => void) => {
      setBusy(true);
      setFailure(undefined);
      try {
        await work();
        done();
      } catch (e) {
        setFailure(errorMessage(e));
      } finally {
        setBusy(false);
      }
    },
  };
}

/** The archive's name without its extension. */
const archiveName = (file: File) => file.name.replace(/\.(tar\.gz|tgz)$/i, '');

/**
 * A signal for each upload, made when it starts; the one running is cancelled when the dialog goes
 * away. Made per upload, not once: a remount (React's dev double mount included) must not leave a
 * signal that starts out cancelled.
 */
function useCancelOnLeave(): () => AbortSignal {
  const running = useRef<AbortController | null>(null);
  useEffect(
    () => () => {
      running.current?.abort();
    },
    [],
  );
  return useCallback(() => {
    const c = new AbortController();
    running.current = c;
    return c.signal;
  }, []);
}

/** Import an archive: one .tar.gz, uploaded with progress, under an id suggested by its name. */
export function ImportArchiveDialog({ open, onClose, taken, onImported, calls }: ImportProps) {
  const [file, setFile] = useState<File | null>(null);
  const [fileError, setFileError] = useState<string>();
  const [progress, setProgress] = useState<number>();
  const imp = useImportId(taken);
  const importing = useImporting();
  // An upload stops when the dialog goes away, so nothing keeps sending in the background.
  const nextSignal = useCancelOnLeave();

  const submit = async () => {
    const noFile = file ? undefined : 'Choose the archive to import.';
    setFileError(noFile);
    if (!imp.validate() || noFile || !file) {
      focusFirstError();
      return;
    }
    const signal = nextSignal();
    await importing.run(
      async () => {
        setProgress(0);
        try {
          await calls.importArchive(file, imp.id, setProgress, signal);
        } finally {
          setProgress(undefined);
        }
      },
      () => {
        onImported({ id: imp.id, name: archiveName(file), replaced: false });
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
      footer={footer(importing.busy, imp, () => void submit())}
    >
      <Failure text={importing.failure} what="import" />
      <FileDrop
        label="Archive"
        accept={['.tar.gz', '.tgz']}
        maxBytes={512 * 1024 * 1024}
        file={file}
        error={fileError}
        {...(progress === undefined ? {} : { progress })}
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

/** Import from a Git repository on the backend's machine: path and branch, then the scenario in it. */
export function ImportRepositoryDialog({
  open,
  onClose,
  taken,
  onImported,
  calls,
  inspect,
}: ImportProps & ReplaceProps) {
  const [source, setSource] = useState<LocalSource>();
  const [sourceError, setSourceError] = useState<string>();
  const imp = useImportId(taken, inspect);
  const importing = useImporting();

  const pick = (s: LocalSource | undefined) => {
    setSource(s);
    setSourceError(undefined);
    if (s) imp.suggest(scenarioName(s.scenarioPath, s.path.split('/').pop() ?? ''));
  };
  const submit = async () => {
    const missing = source ? undefined : 'Find the repository and pick a scenario first.';
    setSourceError(missing);
    if (!imp.validate() || !source) {
      focusFirstError();
      return;
    }
    const replacement = imp.replacement();
    await importing.run(
      () => calls.importLocal(source, imp.id, replacement),
      () => {
        onImported({
          id: imp.id,
          name: scenarioName(source.scenarioPath, imp.id),
          replaced: replacement !== undefined,
        });
      },
    );
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Import from a Git repository"
      dirty={source !== undefined}
      busy={importing.busy}
      busyNote="Copying the scenario and its history out of the repository."
      footer={footer(importing.busy, imp, () => void submit())}
    >
      <Failure text={importing.failure} what="import" />
      {sourceError && (
        <Banner tone="warning" live title="No scenario chosen yet.">
          {sourceError}
        </Banner>
      )}
      <LocalRepositoryFields mode="import" browse={calls.browse} onChange={pick} />
      {source && <ImportIdField imp={imp} />}
    </Dialog>
  );
}

/** Import from GitHub: a repository the account can read, a branch, then the scenario. */
export function ImportGitHubDialog({
  open,
  onClose,
  taken,
  onImported,
  calls,
  inspect,
  signedIn,
  onSignIn,
}: ImportProps & ReplaceProps & { signedIn: boolean; onSignIn?: () => void }) {
  const [source, setSource] = useState<RemoteSource>();
  const imp = useImportId(taken, inspect);
  const importing = useImporting();

  const pick = (s: RemoteSource | undefined) => {
    setSource(s);
    if (s) imp.suggest(scenarioName(s.scenarioPath, s.name));
  };
  const submit = async () => {
    if (!imp.validate() || !source) {
      focusFirstError();
      return;
    }
    const replacement = imp.replacement();
    await importing.run(
      () => calls.importGitHub(source, imp.id, replacement),
      () => {
        onImported({
          id: imp.id,
          name: scenarioName(source.scenarioPath, imp.id),
          replaced: replacement !== undefined,
        });
      },
    );
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Import from GitHub"
      size="lg"
      dirty={source !== undefined}
      busy={importing.busy}
      busyNote="Fetching the branch's history and copying the scenario."
      footer={
        signedIn
          ? footer(importing.busy, imp, () => void submit())
          : (close) => <Button label="Cancel" variant="ghost" onClick={close} />
      }
    >
      {!signedIn ? (
        <Banner
          tone="info"
          title="Connect a GitHub account first"
          actions={<Button label="Connect GitHub account" variant="primary" onClick={onSignIn} />}
        >
          Heracles reads repositories once you sign in with its GitHub App. It reads the repositories you
          grant it, nothing else.
        </Banner>
      ) : (
        <>
          <Failure text={importing.failure} what="import" />
          <GitHubRepositoryFields mode="import" browse={calls.browse} onChange={pick} />
          {source && <ImportIdField imp={imp} />}
        </>
      )}
    </Dialog>
  );
}

/** "Deleted 2 days ago, 2 branches, 3.2 MB": what the restore list says of an archive. */
export function recoveryDescription(r: RecoveryArchive, now: Date): string {
  const what = r.reason === 'unlink' ? 'Unlinked' : 'Deleted';
  const branches = `${String(r.branches)} ${r.branches === 1 ? 'branch' : 'branches'}`;
  return `${what} ${formatRelative(r.createdAt, now).toLowerCase()}, ${branches}, ${formatBytes(r.sizeBytes)}`;
}

/** Restore a deleted or unlinked scenario from its recovery archive, under a new id. */
export function RestoreDialog({ open, onClose, taken, onImported, calls }: ImportProps) {
  const [list, setList] = useState<{ configured: boolean; archives: readonly RecoveryArchive[] }>();
  const [listError, setListError] = useState<string>();
  const [archive, setArchive] = useState('');
  const imp = useImportId(taken);
  const importing = useImporting();
  const suggest = imp.suggest;

  useEffect(() => {
    let live = true;
    calls.recoveries().then(
      (r) => {
        if (!live) return;
        setList(r);
        const first = r.archives.find((a) => !a.damaged);
        if (first) {
          setArchive(first.name);
          suggest(first.scenario);
        }
      },
      (e: unknown) => {
        if (live) setListError(errorMessage(e));
      },
    );
    return () => {
      live = false;
    };
    // The list is read once per opening; `suggest` changes with every keystroke.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [calls]);

  const pick = (v: string) => {
    setArchive(v);
    imp.suggest(list?.archives.find((r) => r.name === v)?.scenario ?? '');
  };
  const submit = async () => {
    if (!archive || !imp.validate()) {
      focusFirstError();
      return;
    }
    await importing.run(
      () => calls.restore(archive, imp.id),
      () => {
        onImported({ id: imp.id, name: imp.id, replaced: false });
      },
    );
  };
  const now = new Date();
  const usable = list?.archives.some((a) => !a.damaged) === true;
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Restore a deleted scenario"
      busy={importing.busy}
      busyNote="Unpacking the recovery archive."
      footer={
        usable
          ? footer(importing.busy, imp, () => void submit(), 'Restore')
          : (close) => <Button label="Close" variant="ghost" onClick={close} />
      }
    >
      <Failure text={importing.failure} what="restore" />
      {listError && (
        <Banner tone="danger" title="Could not list the recovery archives.">
          {listError}
        </Banner>
      )}
      {!list && !listError && <Skeleton width={0.8} />}
      {list && !list.configured && (
        <Banner tone="info" title="No recovery folder is configured">
          Set vcs.recovery_dir in Settings: deleting or unlinking a scenario under version control then keeps
          a recovery archive there.
        </Banner>
      )}
      {list?.configured && list.archives.length === 0 && <p>No scenario was deleted or unlinked yet.</p>}
      {usable && (
        <>
          <RadioGroup
            legend="Recovery archive"
            options={list.archives.map((r) => ({
              value: r.name,
              label: r.scenario,
              description: recoveryDescription(r, now),
              ...(r.damaged && { disabledReason: 'The archive is damaged: it cannot be restored.' }),
            }))}
            value={archive}
            onChange={pick}
          />
          <ImportIdField imp={imp} />
        </>
      )}
    </Dialog>
  );
}
