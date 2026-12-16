import { Button, CodeBlock, Dialog } from '../../../components';
import { convertCommand } from '../convert';
import type { VMImage } from '../types';

export interface FixDialogProps {
  open: boolean;
  onClose: () => void;
  image: VMImage;
  folder: string;
  /** Converts on the host; unset until the backend offers it, and then only the command is shown. */
  onConvert?: (() => void) | undefined;
}

/** The fix for a file no role can use: Heracles converts it, or the user runs the command. */
export function FixDialog({ open, onClose, image: i, folder, onConvert }: FixDialogProps) {
  const target =
    i.fix === 'flatten'
      ? i.name.replace(/\.qcow2$/, '') + '-flat.qcow2'
      : i.name.replace(/\.[^.]*$/, '') + '.qcow2';
  const command = `cd ${folder}\n${convertCommand(i.name, i.format)}`;
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={onConvert ? `Convert ${i.name} to qcow2?` : `Fix ${i.name}`}
      footer={(close) =>
        onConvert ? (
          <>
            <Button label="Cancel" variant="ghost" onClick={close} />
            <Button label="Convert" variant="primary" onClick={onConvert} />
          </>
        ) : (
          <Button label="Close" variant="ghost" onClick={close} />
        )
      }
    >
      {onConvert ? (
        <p className="sc-vm-text">
          {`Heracles writes ${target} next to it and keeps the original; delete that one when the copy works. It may take several minutes and needs about the file's virtual size in free space.`}
        </p>
      ) : (
        <p className="sc-vm-text">
          {i.fix === 'decompress'
            ? 'Run this on the host, then refresh. Delete the archive once the file inside is listed.'
            : 'Heracles cannot convert it yet. Run this on the host, then refresh the page.'}
        </p>
      )}
      {!onConvert && <CodeBlock variant="shell" code={command} />}
    </Dialog>
  );
}
