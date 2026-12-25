import { useCallback, useEffect, useId, useRef, useState } from 'react';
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
  /** Asks the backend what the file is, from its first bytes, and whether the name can be used. */
  inspect: (file: File, name: string) => Promise<Verdict>;
  /**
   * Starts the upload; the dialog closes and the page shows its progress. The verdict is unset for a
   * file that could not be checked.
   */
  onUpload: (file: File, name: string, verdict: Verdict | undefined) => void;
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
  // Kept with the file and the name it is about, so an answer never shows on a newer choice.
  const [checked, setChecked] = useState<{ file: File; name: string; result: Verdict | 'unreadable' }>();
  const found = checked?.file === file ? checked.result : null;

  const newest = useRef(0);
  const gone = useRef(false);
  const { busy, run } = useSubmit();

  /** Asks about the file under a name; what cannot be checked is left to the upload. */
  const check = useCallback(
    async (f: File, n: string) => {
      const mine = ++newest.current;
      const result = await inspect(f, n).catch(() => 'unreadable' as const);
      if (mine === newest.current) setChecked({ file: f, name: n, result });
      return result === 'unreadable' ? undefined : result;
    },
    [inspect],
  );
  useEffect(() => {
    if (file) void check(file, file.name);
  }, [file, check]);
  useEffect(() => {
    gone.current = false;
    return () => {
      gone.current = true;
    };
  }, []);

  const error = found && found !== 'unreadable' && checked?.name === name ? found.nameProblem : undefined;
  const usable = found !== null && found !== 'unreadable' && found.usableAs.length > 0;

  const submit = () =>
    run(async () => {
      if (!file) return;
      const verdict = await check(file, name);
      if (!gone.current && !verdict?.nameProblem) onUpload(file, name, verdict);
    });

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Upload a VM image"
      dirty={file !== null}
      dirtyName="this upload"
      busy={busy}
      busyNote="Checking the file."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={close} />
          {file && (
            <Button
              label={found === null || usable ? 'Upload' : 'Upload anyway'}
              variant="primary"
              busy={busy}
              onClick={() => void submit()}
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
          onBlur={() => void check(file, name)}
        />
      )}
    </Dialog>
  );
}
