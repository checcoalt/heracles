import { useState, useCallback } from 'react';
import {
  Banner,
  Button,
  CodeBlock,
  Dialog,
  Identifier,
  Skeleton,
  TextField,
  focusFirstError,
} from '../../components';
import { idFromName } from '../../features/nodeTypes/nodeTypeForm';
import type { CustomNodeType } from '../../features/nodeTypes/types';
import { LoadFailedNotice } from '../../features/loading/LoadFailed';
import { errorMessage } from '../../format/errorMessage';
import { useResource } from '../../hooks/useResource';

// The backend's rule for the id of an authored type.
const ID_RE = /^[a-z][a-z0-9_]{0,62}$/;

interface TypeDialogProps {
  type: CustomNodeType;
  onClose: () => void;
}

/** Deletes a type, after saying what it does to the scenarios that place it. */
export function DeleteNodeTypeDialog({
  type,
  onClose,
  onDeleted,
}: TypeDialogProps & {
  /** Deletes the type; a rejection is shown in the dialog. */
  onDeleted: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const submit = async () => {
    setBusy(true);
    setFailure(undefined);
    try {
      await onDeleted();
    } catch (e) {
      setFailure(errorMessage(e));
      setBusy(false);
    }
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
        <Identifier value={`${type.id}.yaml`} copy={false} /> is removed from the library; there is no undo. A
        scenario that places this type will not open until its nodes get another type, or this one is created
        again.{disk}
      </p>
    </Dialog>
  );
}

/** Why `id` cannot name a new type, or undefined when it can. */
function idError(id: string, taken: ReadonlySet<string>): string | undefined {
  if (!id) return 'Enter an id.';
  if (!ID_RE.test(id)) return 'Start with a lowercase letter; then use lowercase letters, digits and _.';
  if (taken.has(id)) return `A type with this id already exists. Pick another, such as ${id}_copy.`;
  return undefined;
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
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const dirty = name !== initialName || id !== initialId;
  const nameError = name.trim() ? undefined : 'Enter a name.';
  const idProblem = idError(id, taken);
  const submit = async () => {
    setShown({ name: true, id: true });
    if (nameError || idProblem) {
      focusFirstError();
      return;
    }
    setBusy(true);
    setFailure(undefined);
    try {
      await onDuplicated({ id, name: name.trim() });
    } catch (e) {
      setFailure(errorMessage(e));
      setBusy(false);
    }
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

/** The type's library file as the backend writes it, read-only, in a drawer. */
export function YamlDrawer({
  type,
  render,
  onClose,
}: TypeDialogProps & { render: (t: CustomNodeType) => Promise<string> }) {
  const load = useCallback(() => render(type), [render, type]);
  const yaml = useResource(load);
  return (
    <Dialog
      open
      onClose={onClose}
      title={`${type.id}.yaml`}
      variant="drawer"
      meta="As saved. Edits show here after Save."
      footer={(close) => <Button label="Close" onClick={close} />}
    >
      {yaml.status === 'failed' ? (
        <LoadFailedNotice what="the file" reason={yaml.failure} onRetry={yaml.reload} />
      ) : yaml.data === undefined ? (
        <Skeleton />
      ) : (
        <CodeBlock language="yaml" code={yaml.data} caption={`~/.heracles/nodes/custom/${type.id}.yaml`} />
      )}
    </Dialog>
  );
}
