import { useState, useCallback } from 'react';
import { Banner, Button, Dialog, Identifier, TextField, focusFirstError } from '../../components';
import { CodeDrawer, LoadedCode, type LoadedCodeProps } from '../../features/code/CodeDrawer';
import { idFromName, typeIdError } from '../../features/nodeTypes/nodeTypeForm';
import type { CustomNodeType, NodeTypeFile } from '../../features/nodeTypes/types';
import { useSubmit } from '../../hooks/useSubmit';

interface TypeDialogProps {
  type: CustomNodeType;
  onClose: () => void;
}

/** Deletes a type, after saying what it does to the scenarios that use it. */
export function DeleteNodeTypeDialog({
  type,
  onClose,
  onDeleted,
}: TypeDialogProps & {
  /** Deletes the type; a rejection is shown in the dialog. */
  onDeleted: () => Promise<void>;
}) {
  const { busy, failure, run } = useSubmit();
  const submit = async () => {
    await run(() => onDeleted());
  };
  const disk = type.vm ? ` The disk ${type.vm.disk} stays in VM images.` : '';
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Delete ${type.name}?`}
      size="sm"
      busy={busy}
      busyNote="Deleting the type from the library."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" data-autofocus onClick={close} />
          <Button label="Delete type" variant="danger" busy={busy} onClick={() => void submit()} />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title={`Could not delete ${type.name}`} live>
          {failure}
        </Banner>
      )}
      <p className="sc-mn-dialog-text">
        <Identifier value={`${type.id}.yaml`} copy={false} /> is removed from the library; there is no undo.
        Scenarios keep the copy they carry.{disk}
      </p>
    </Dialog>
  );
}

/** Copies a type under a new name and id; the copy opens in the editor. */
export function DuplicateNodeTypeDialog({
  type,
  taken,
  onClose,
  onDuplicated,
}: TypeDialogProps & {
  taken: ReadonlySet<string>;
  /** Creates the copy; a rejection is shown in the dialog. */
  onDuplicated: (v: { id: string; name: string }) => Promise<void>;
}) {
  const initialName = `${type.name} copy`;
  const initialId = idFromName(initialName);
  const [name, setName] = useState(initialName);
  const [id, setId] = useState(initialId);
  const [idEdited, setIdEdited] = useState(false);
  const [shown, setShown] = useState({ name: false, id: false });
  const { busy, failure, run } = useSubmit();
  const dirty = name !== initialName || id !== initialId;
  const nameError = name.trim() ? undefined : 'Enter a name.';
  const idProblem = typeIdError(id, taken);
  const submit = async () => {
    setShown({ name: true, id: true });
    if (nameError || idProblem) {
      focusFirstError();
      return;
    }
    await run(() => onDuplicated({ id, name: name.trim() }));
  };
  return (
    <Dialog
      open
      onClose={onClose}
      title={`Duplicate ${type.name}`}
      size="sm"
      dirty={dirty}
      dirtyName="the copy"
      busy={busy}
      busyNote="Copying the type."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={close} />
          <Button label="Duplicate type" variant="primary" busy={busy} onClick={() => void submit()} />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title="Could not create the copy" live>
          {failure}
        </Banner>
      )}
      <TextField
        label="Name"
        value={name}
        error={shown.name ? nameError : undefined}
        onChange={(e) => {
          setName(e.target.value);
          if (!idEdited) setId(idFromName(e.target.value));
        }}
        onBlur={() => {
          setShown((s) => ({ ...s, name: true }));
        }}
      />
      <TextField
        label="Id"
        mono
        value={id}
        hint="Follows the name until you edit it. Fixed after creation."
        error={shown.id ? idProblem : undefined}
        onChange={(e) => {
          setId(e.target.value);
          setIdEdited(true);
        }}
        onBlur={() => {
          setShown((s) => ({ ...s, id: true }));
        }}
      />
      <p className="sc-mn-dialog-hint">Everything else is copied. The copy opens in the editor.</p>
    </Dialog>
  );
}

interface TypeFileProps {
  id: string;
  read: (id: string) => Promise<NodeTypeFile>;
}

/** What a view of the type's file shows, as it is on disk. */
function useTypeFile({ id, read }: TypeFileProps): LoadedCodeProps {
  const load = useCallback(async () => {
    const { yaml, path } = await read(id);
    return { text: yaml, caption: path };
  }, [read, id]);
  return { what: 'the file', language: 'yaml', load };
}

/** The type's file, read-only. */
export function TypeFile(p: TypeFileProps) {
  return <LoadedCode {...useTypeFile(p)} />;
}

/** The type's file, in a drawer. */
export function YamlDrawer({ onClose, ...p }: TypeFileProps & { onClose: () => void }) {
  return (
    <CodeDrawer
      {...useTypeFile(p)}
      title={`${p.id}.yaml`}
      meta="As saved. Edits show here after Save."
      onClose={onClose}
    />
  );
}
