import { useEffect, useId, useState } from 'react';
import { Banner, Button, CodeBlock, Dialog, FileDrop, Tag, TextField } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { useSubmit } from '../../../hooks/useSubmit';
import { WarningIcon } from '../../../icons';
import { ROLE_TEXT } from '../library';
import { convertCommand } from '../convert';
import type { Verdict } from '../types';

export interface UploadDialogProps {
  open: boolean;
  onClose: () => void;
  /** A file dropped on the page, chosen already. */
  initialFile?: File | null;
  maxBytes: number;
  /** Asks the backend what the file is, from its first bytes. */
  inspect: (file: File) => Promise<Verdict>;
  /**
   * Starts the upload, whose progress the page shows once the backend has taken the file; a rejection
   * is shown in the dialog. The verdict is unset for a file that was not checked.
   */
  onUpload: (file: File, name: string, verdict: Verdict | undefined) => Promise<void>;
}

/** Upload one file: what it is, what a vm node can do with it, and the name it gets. */
export function UploadDialog({
  open,
  onClose,
  initialFile = null,
  maxBytes,
  inspect,
  onUpload,
}: UploadDialogProps) {
  const nameId = useId();
  const [file, setFile] = useState<File | null>(initialFile);
  const [name, setName] = useState(initialFile?.name ?? '');
  // Kept with the file it is about, so an answer never shows on a newer choice.
  const [checked, setChecked] = useState<{ file: File; result: Verdict | 'unreadable' }>();
  const found = checked?.file === file ? checked.result : null;
  const verdict = found === null || found === 'unreadable' ? undefined : found;
  const usable = verdict !== undefined && verdict.usableAs.length > 0;
  const { busy, failure, run, clear } = useSubmit();

  useEffect(() => {
    if (!file) return;
    let current = true;
    void inspect(file)
      .catch(() => 'unreadable' as const)
      .then((result) => {
        if (current) setChecked({ file, result });
      });
    return () => {
      current = false;
    };
  }, [file, inspect]);

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Upload a VM image"
      dirty={file !== null}
      dirtyName="this upload"
      busy={busy}
      busyNote="Starting the upload."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={close} />
          {file && (
            <Button
              label={found === null || usable ? 'Upload' : 'Upload anyway'}
              variant="primary"
              busy={busy}
              onClick={() => void run(() => onUpload(file, name, verdict))}
            />
          )}
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title="Could not start the upload" live>
          {failure}
        </Banner>
      )}
      <FileDrop
        label="File"
        accept={['']}
        maxBytes={maxBytes}
        hint={`A qcow2 disk, a 32-bit multiboot ELF kernel or a raw USB image, up to ${formatBytes(maxBytes)}`}
        file={file}
        onFile={(f) => {
          setFile(f);
          setName(f?.name ?? '');
          clear();
        }}
      />
      {file && found === 'unreadable' && (
        <Banner tone="warning" title="Heracles could not check this file yet.">
          Heracles checks it again once it is uploaded.
        </Banner>
      )}
      {file && verdict && (
        <div className="sc-vm-found" aria-live="polite">
          <p className="sc-vm-text">
            {verdict.formatText}
            {verdict.virtualBytes !== undefined && `, ${formatBytes(verdict.virtualBytes)} virtual`}
          </p>
          {usable ? (
            <div className="sc-vm-tags">
              <span className="sc-vm-text">Usable as</span>
              {verdict.usableAs.map((r) => (
                <Tag key={r} label={ROLE_TEXT[r].label} />
              ))}
            </div>
          ) : (
            <Tag label="Not usable" tone="warning" icon={WarningIcon} />
          )}
          {verdict.problem && (
            <Banner
              tone={usable ? 'info' : 'warning'}
              title={usable ? 'Note.' : 'A vm node cannot use this file.'}
            >
              {verdict.problem}
            </Banner>
          )}
          {!usable && verdict.fix && (
            <CodeBlock
              variant="shell"
              caption="Fix it on the host, then upload the result"
              code={convertCommand(file.name, verdict.format)}
            />
          )}
        </div>
      )}
      {file && (
        <TextField
          id={nameId}
          label="Name in the library"
          mono
          value={name}
          hint="Node types name the image by this file name."
          onChange={(e) => {
            setName(e.target.value);
            clear();
          }}
        />
      )}
    </Dialog>
  );
}
