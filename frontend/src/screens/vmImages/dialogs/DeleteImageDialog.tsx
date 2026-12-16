import { useId, useState } from 'react';
import { Link } from 'react-router-dom';
import { Banner, Button, Dialog, TextField } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { usersText } from '../library';
import type { VMImage } from '../types';

export interface DeleteImageDialogProps {
  open: boolean;
  onClose: () => void;
  image: VMImage;
  /** Confirmed: the dialog closes and the row shows the deletion running. */
  onConfirm: () => void;
}

/** Delete one image; when node types or scenarios name it, list them and ask for its name. */
export function DeleteImageDialog({ open, onClose, image: i, onConfirm }: DeleteImageDialogProps) {
  const id = useId();
  const [typed, setTyped] = useState('');
  const [tried, setTried] = useState(false);
  const used = i.usedBy.length > 0;
  const confirm = () => {
    setTried(true);
    if (!used || typed === i.name) onConfirm();
  };
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Delete ${i.name}?`}
      size={used ? 'md' : 'sm'}
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" data-autofocus onClick={close} />
          <Button label="Delete image" variant="danger" onClick={confirm} />
        </>
      )}
    >
      {used && (
        <>
          <Banner
            tone="danger"
            title={`${usersText(i)} ${i.usedBy.length === 1 ? 'uses' : 'use'} this image.`}
          >
            Each fails on its next deploy until it names another image.
          </Banner>
          <ul className="sc-vm-users">
            {i.usedBy.map((u) => (
              <li key={`${u.kind}:${u.id}`}>
                <Link to={u.kind === 'nodeType' ? `/my-nodes/${u.id}` : `/scenarios/${u.id}`}>{u.name}</Link>
                <span className="sc-vm-sub">
                  {u.kind === 'nodeType' ? 'node type' : u.running ? 'scenario, running now' : 'scenario'}
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      <p className="sc-vm-text">{`${formatBytes(i.sizeBytes)} are freed. This cannot be undone.`}</p>
      {used && (
        <TextField
          id={id}
          label={`Type ${i.name} to confirm`}
          mono
          autoComplete="off"
          value={typed}
          error={tried && typed !== i.name ? `Type ${i.name} exactly, or cancel.` : undefined}
          onChange={(e) => {
            setTyped(e.target.value);
          }}
        />
      )}
    </Dialog>
  );
}
