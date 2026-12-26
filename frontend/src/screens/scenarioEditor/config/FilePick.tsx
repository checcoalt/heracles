import { useMemo, useRef, useState } from 'react';
import { Button, Dialog, Select, TextField } from '../../../components';
import { EditIcon, NewFileIcon, UploadIcon } from '../../../icons';
import { useSubmit } from '../../../hooks/useSubmit';
import { ScenarioFileEditor } from '../files/FileEditorLoader';
import {
  baseName,
  buildTree,
  folderLabel,
  joinPath,
  nameProblem,
  namesIn,
  parentOf,
  ROOT,
} from '../files/tree';
import { useUpload } from '../files/useUpload';
import type { ConfigContext, NodeSources } from './sectionProps';

export interface FilePickProps {
  label: string;
  /** The file picked, as the node names it: "files/plant.py". */
  value: string;
  ctx: ConfigContext;
  hint: string;
  /** The extension of the files it takes, for the upload: ".fmu". */
  accept: string;
  /** For a script: the text a new one starts from, and its name when the node names none yet. */
  script?: { template: string; name: string };
  error?: string | undefined;
  /** Called with the file picked and the one it takes the place of: an upload can end after another was picked. */
  onChange: (path: string, was: string) => void;
}

/** A file of src/files to pick, with the ways to bring one in: upload it, or write a script here. */
export function FilePick({ label, value, ctx, hint, error, onChange, ...actions }: FilePickProps) {
  const missing = value !== '' && !ctx.files.includes(value);
  return (
    <div>
      <Select
        label={label}
        mono
        value={value}
        hint={hint}
        error={error}
        options={[
          { value: '', label: 'Choose a file of src/files' },
          ...(missing ? [{ value, label: `${value} (not in the scenario)` }] : []),
          ...ctx.files.map((f) => ({ value: f, label: f })),
        ]}
        onChange={(e) => {
          onChange(e.target.value, value);
        }}
      />
      {ctx.fileCalls && (
        <FileActions
          {...actions}
          label={label}
          value={value}
          ctx={ctx}
          calls={ctx.fileCalls}
          onChange={onChange}
        />
      )}
    </div>
  );
}

/** Edit, New script and Upload, on the calls of the Files panel. */
function FileActions({
  label,
  value,
  ctx,
  calls,
  accept,
  script,
  onChange,
}: Pick<FilePickProps, 'label' | 'value' | 'ctx' | 'accept' | 'script' | 'onChange'> & {
  calls: NonNullable<NodeSources['fileCalls']>;
}) {
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<string>();
  const input = useRef<HTMLInputElement>(null);
  const { files, folders } = calls;
  const tree = useMemo(() => buildTree(files, folders), [files, folders]);
  // A new file goes beside the one the node names.
  const folder = value.startsWith(`${ROOT}/`) ? parentOf(value) : ROOT;
  const present = ctx.files.includes(value);
  const { upload, confirmation } = useUpload({
    ...calls,
    taken: (at) => namesIn(tree, at),
    onUploaded: (at, [file]) => {
      if (file) onChange(joinPath(at, file.name), value);
    },
  });
  return (
    <div className="sc-mn-field-action">
      {script && present && (
        <Button
          label="Edit script"
          icon={EditIcon}
          variant="ghost"
          size="sm"
          onClick={() => {
            setEditing(value);
          }}
        />
      )}
      {script && (
        <Button
          label="New script"
          icon={NewFileIcon}
          variant="ghost"
          size="sm"
          onClick={() => {
            setCreating(true);
          }}
        />
      )}
      <Button
        label="Upload"
        icon={UploadIcon}
        variant="ghost"
        size="sm"
        onClick={() => input.current?.click()}
      />
      <input
        ref={input}
        type="file"
        hidden
        aria-label={`${label} to upload`}
        accept={accept}
        onChange={(e) => {
          upload(folder, [...(e.target.files ?? [])]);
          e.target.value = '';
        }}
      />
      {confirmation}
      {script && creating && (
        <NewScriptDialog
          folder={folder}
          taken={namesIn(tree, folder)}
          initial={value !== '' && !present ? baseName(value) : script.name}
          create={(path) => calls.onCreateFile(path, script.template)}
          onClose={() => {
            setCreating(false);
          }}
          onCreated={(path) => {
            setCreating(false);
            onChange(path, value);
            setEditing(path);
          }}
        />
      )}
      {editing !== undefined && (
        <ScenarioFileEditor
          key={editing}
          file={{
            // One just created is in the list at its next read.
            ...(files.find((f) => f.path === editing) ?? { path: editing, size: 0 }),
            users: ctx.fileUsers.get(editing) ?? [],
          }}
          calls={calls}
          onClose={() => {
            setEditing(undefined);
          }}
        />
      )}
    </div>
  );
}

/** Names a new script; Create writes it, and the editor opens on it. */
function NewScriptDialog({
  folder,
  taken,
  initial,
  create,
  onClose,
  onCreated,
}: {
  folder: string;
  taken: readonly string[];
  initial: string;
  /** Writes the file; a rejection was told already. */
  create: (path: string) => Promise<void> | void;
  onClose: () => void;
  onCreated: (path: string) => void;
}) {
  const [name, setName] = useState(initial);
  const [tried, setTried] = useState(false);
  const { busy, run } = useSubmit();
  const problem = nameProblem(name, taken, folder);
  const submit = async () => {
    setTried(true);
    if (problem) return;
    const path = joinPath(folder, name.trim());
    await run(
      () => create(path),
      () => {
        onCreated(path);
      },
    );
  };
  return (
    <Dialog
      open
      size="sm"
      title="New script"
      busy={busy}
      busyNote="Creating the script."
      onClose={onClose}
      footer={(close) => (
        <>
          <Button label="Cancel" onClick={close} />
          <Button label="Create" variant="primary" busy={busy} onClick={() => void submit()} />
        </>
      )}
    >
      <TextField
        label="Name"
        mono
        value={name}
        hint={`In ${folderLabel(folder)}, with a working example to change.`}
        error={tried ? problem : undefined}
        onChange={(e) => {
          setName(e.target.value);
        }}
      />
    </Dialog>
  );
}
