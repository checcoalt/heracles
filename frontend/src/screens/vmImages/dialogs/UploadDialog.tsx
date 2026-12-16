import { useEffect, useId, useState } from 'react';
import { Banner, Button, CodeBlock, Dialog, FileDrop, Tag, TextField } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { WarningIcon } from '../../../icons';
import { nameProblem, ROLE_TEXT } from '../library';
import { convertCommand } from '../convert';
import type { Verdict } from '../types';

export interface UploadDialogProps {
  open: boolean;
  onClose: () => void;
  /** A file dropped on the page, chosen already. */
  initialFile?: File | null;
  /** The names in the library, so a taken one is caught before the upload. */
  taken: readonly string[];
  maxBytes: number;
  /** Asks the backend what the file is, from its first bytes. */
  inspect: (file: File, name: string) => Promise<Verdict>;
  /** Starts the upload; the dialog closes and the page shows its progress. */
  onUpload: (file: File, name: string) => void;
}

/** Upload one file: what it is, what a vm node can do with it, and the name it gets. */
export function UploadDialog({
  open,
  onClose,
  initialFile = null,
  taken,
  maxBytes,
  inspect,
  onUpload,
}: UploadDialogProps) {
  const nameId = useId();
  const [file, setFile] = useState<File | null>(initialFile);
  const [name, setName] = useState(initialFile?.name ?? '');
  const [touched, setTouched] = useState(false);
  // Kept with the file it describes, so a newer choice never shows an older file's result.
  const [sniffed, setRead] = useState<{ file: File; result: Verdict | 'unreadable' } | null>(null);
  const found = sniffed?.file === file ? sniffed.result : null;

  useEffect(() => {
    if (!file) return;
    let live = true;
    // The name the file arrives with: the verdict is about its bytes, not the name typed later.
    inspect(file, file.name).then(
      (result) => {
        if (live) setRead({ file, result });
      },
      () => {
        if (live) setRead({ file, result: 'unreadable' });
      },
    );
    return () => {
      live = false;
    };
  }, [file, inspect]);

  const error = touched ? nameProblem(name, taken) : undefined;
  const usable = found !== null && found !== 'unreadable' && found.usableAs.length > 0;

  const submit = () => {
    setTouched(true);
    if (!file || nameProblem(name, taken)) return;
    onUpload(file, name);
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Upload a VM image"
      dirty={file !== null}
      dirtyName="this upload"
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={close} />
          {file && (
            <Button
              label={found === null || usable ? 'Upload' : 'Upload anyway'}
              variant="primary"
              onClick={submit}
            />
          )}
        </>
      )}
    >
      <FileDrop
        label="File"
        accept={['']}
        maxBytes={maxBytes}
        hint={`A qcow2 disk, a 32-bit multiboot ELF kernel or a raw USB image, up to ${formatBytes(maxBytes)}`}
        file={file}
        onFile={(f) => {
          setFile(f);
          setName(f?.name ?? '');
          setTouched(false);
        }}
      />
      {file && found === 'unreadable' && (
        <Banner tone="warning" title="Heracles could not check this file yet.">
          Heracles checks it again once it is uploaded.
        </Banner>
      )}
      {file && found && found !== 'unreadable' && (
        <div className="sc-vm-found" aria-live="polite">
          <p className="sc-vm-text">
            {found.formatText}
            {found.virtualBytes !== undefined && `, ${formatBytes(found.virtualBytes)} virtual`}
          </p>
          {usable ? (
            <div className="sc-vm-tags">
              <span className="sc-vm-text">Usable as</span>
              {found.usableAs.map((r) => (
                <Tag key={r} label={ROLE_TEXT[r].label} />
              ))}
            </div>
          ) : (
            <Tag label="Not usable" tone="warning" icon={WarningIcon} />
          )}
          {found.problem && (
            <Banner
              tone={usable ? 'info' : 'warning'}
              title={usable ? 'Note.' : 'A vm node cannot use this file.'}
            >
              {found.problem}
            </Banner>
          )}
          {!usable && found.fix && (
            <CodeBlock
              variant="shell"
              caption="Fix it on the host, then upload the result"
              code={convertCommand(file.name, found.format)}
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
          error={error}
          hint="Node types name the image by this file name."
          onChange={(e) => {
            setName(e.target.value);
          }}
          onBlur={() => {
            setTouched(true);
          }}
        />
      )}
    </Dialog>
  );
}
