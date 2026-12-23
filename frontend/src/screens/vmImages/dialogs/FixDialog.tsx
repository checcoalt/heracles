import { Button, CodeBlock, Dialog } from '../../../components';
import { convertCommand } from '../convert';
import type { VMImage } from '../types';

export interface FixDialogProps {
  open: boolean;
  onClose: () => void;
  image: VMImage;
  folder: string;
}

/** The fix for a file no role can use: the command to run on the host. */
export function FixDialog({ open, onClose, image: i, folder }: FixDialogProps) {
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Fix ${i.name}`}
      footer={(close) => <Button label="Close" variant="ghost" onClick={close} />}
    >
      <p className="sc-vm-text">
        {i.fix === 'decompress'
          ? 'Run this on the host, then refresh. Delete the archive once the file inside is listed.'
          : 'Run this on the host, then refresh. It writes a copy and keeps the original.'}
      </p>
      <CodeBlock variant="shell" code={`cd ${folder}\n${convertCommand(i.name, i.format)}`} />
    </Dialog>
  );
}
