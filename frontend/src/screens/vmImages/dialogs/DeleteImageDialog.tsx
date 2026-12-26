import { useId, useState } from 'react';
import { Banner, Button, Dialog, TextField } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { UserList } from '../UserList';
import { usersText, type ImageUse } from '../library';
import type { VMImage } from '../types';

export interface DeleteImageDialogProps {
  open: boolean;
  onClose: () => void;
  image: VMImage;
  /** Who names it. */
  use: ImageUse;
  /** Confirmed: the dialog closes and the row shows the deletion running. */
  onConfirm: () => void;
}

/** Delete one image; when node types or scenarios name it, or may, say so and ask for its name. */
export function DeleteImageDialog({ open, onClose, image: i, use, onConfirm }: DeleteImageDialogProps) {
  const id = useId();
  const [typed, setTyped] = useState('');
  const [tried, setTried] = useState(false);
  const used = use.users.length > 0;
  const ask = used || !use.known;
  const running = use.users.some((u) => u.running);
  const confirm = () => {
    setTried(true);
    if (!ask || typed === i.name) onConfirm();
  };
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Delete ${i.name}?`}
      size={ask ? 'md' : 'sm'}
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
            title={`${usersText(use.users)} ${use.users.length === 1 ? 'uses' : 'use'} this image.`}
          >
            A scenario that names it fails its next deploy, until it names another image.
          </Banner>
          <UserList users={use.users} />
        </>
      )}
      {!use.known && (
        <Banner
          tone="warning"
          title={`It is not known whether anything${used ? ' else' : ''} uses this image.`}
        >
          Not every node type and scenario could be read.
        </Banner>
      )}
      <p className="sc-vm-text">
        {`${formatBytes(i.sizeBytes)} are freed${running ? ' when the scenarios running now stop' : ''}. This cannot be undone.`}
      </p>
      {ask && (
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
