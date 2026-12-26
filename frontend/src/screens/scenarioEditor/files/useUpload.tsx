import { useState, type ReactNode } from 'react';
import { Button, Dialog, formatBytes, useToast } from '../../../components';
import { count } from '../../../format/plural';
import { folderLabel } from './tree';

/** An upload waiting for the user to confirm it replaces files. */
interface PendingUpload {
  folder: string;
  files: readonly File[];
  conflicts: readonly string[];
}

/** The calls an upload into the scenario runs on. */
export interface UploadCalls {
  /** The largest file an upload takes, in bytes; without it only the backend refuses one. */
  maxUploadBytes?: number;
  /** Uploads files into a folder, replacing those of the same name; a rejection was told already. */
  onUpload: (folder: string, files: readonly File[]) => Promise<void> | void;
}

/** What an upload needs of the scenario's files, and who hears that it ended. */
interface UploadTarget extends UploadCalls {
  /** The names already in a folder. */
  taken: (folder: string) => readonly string[];
  /** The files are in the folder. */
  onUploaded: (folder: string, files: readonly File[]) => void;
}

/**
 * Uploads files into a folder of the scenario: it says which are too large, asks before replacing one,
 * and says when they were uploaded. `confirmation` is the question, to draw while it is open.
 */
export function useUpload({ maxUploadBytes = Infinity, onUpload, taken, onUploaded }: UploadTarget): {
  upload: (folder: string, files: readonly File[]) => void;
  confirmation: ReactNode;
} {
  const toast = useToast();
  const [pending, setPending] = useState<PendingUpload>();

  const send = (folder: string, list: readonly File[]) => {
    const uploaded = () => {
      toast({ tone: 'success', text: `Uploaded ${count(list.length, 'file')} to ${folderLabel(folder)}` });
      onUploaded(folder, list);
    };
    void Promise.resolve(onUpload(folder, list)).then(uploaded, () => undefined);
  };

  const upload = (folder: string, list: readonly File[]) => {
    const tooBig = list.filter((f) => f.size > maxUploadBytes);
    if (tooBig.length > 0)
      toast({
        tone: 'danger',
        text:
          tooBig.length === 1
            ? `${tooBig[0]?.name ?? ''} is too large to upload.`
            : `${String(tooBig.length)} files are too large to upload.`,
        detail: `The limit is ${formatBytes(maxUploadBytes)} a file${
          tooBig.length === 1
            ? `; it is ${formatBytes(tooBig[0]?.size ?? 0)}`
            : `: ${tooBig.map((f) => f.name).join(', ')}`
        }.`,
      });
    const ok = list.filter((f) => f.size <= maxUploadBytes);
    if (ok.length === 0) return;
    const names = taken(folder);
    const conflicts = ok.map((f) => f.name).filter((n) => names.includes(n));
    if (conflicts.length > 0) setPending({ folder, files: ok, conflicts });
    else send(folder, ok);
  };

  const confirmation = pending && (
    <Dialog
      open
      size="sm"
      title={
        pending.conflicts.length === 1
          ? `Replace ${pending.conflicts[0] ?? ''}?`
          : `Replace ${String(pending.conflicts.length)} files?`
      }
      onClose={() => {
        setPending(undefined);
      }}
      footer={(close) => (
        <>
          <Button label="Cancel" onClick={close} data-autofocus />
          <Button
            label="Replace"
            variant="primary"
            onClick={() => {
              setPending(undefined);
              send(pending.folder, pending.files);
            }}
          />
        </>
      )}
    >
      <p>
        {folderLabel(pending.folder)} already has {pending.conflicts.join(', ')}. The upload replaces{' '}
        {pending.conflicts.length === 1 ? 'it' : 'them'}.
      </p>
    </Dialog>
  );
  return { upload, confirmation };
}
