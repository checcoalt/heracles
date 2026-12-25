import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useToast } from '../../../components';
import { saveBlob } from '../../../api/download';
import { ApiError } from '../../../api/errors';
import {
  StaleRevisionError,
  type FileListing,
  type FileText,
  type ScenarioFilesApi,
} from '../../../api/scenarioFiles';
import { errorMessage } from '../../../format/errorMessage';
import { useResource } from '../../../hooks/useResource';
import type { FilesPanelProps } from './FilesPanel';
import { baseName, folderLabel, joinPath } from './tree';
import type { BufferState } from './types';

/** What a deletion took, so Undo can put it back: a file's bytes, or an empty folder. */
type Removed = Blob | 'folder' | { lost: string };

/** The files before the listing is read: one list, so nothing that follows them starts again. */
const NO_FILES: FileListing['files'] = [];

/** How many recent deletions keep their bytes for Undo. */
const UNDO_KEPT = 5;

/** The Files panel's props the hook supplies; the screen adds deployed, onShowChange and initial. */
export type ScenarioFilesProps = Omit<FilesPanelProps, 'deployed' | 'onShowChange' | 'initial'>;

/** The files of a scenario for its editor. */
export interface ScenarioFiles {
  panel: ScenarioFilesProps;
  /** Every file's path, for the pickers of node configurations. */
  paths: readonly string[];
  /** The open editor's unsaved work by path, which leaving the page would lose. */
  buffers: Readonly<Record<string, BufferState>>;
}

/** The sentence of a write that failed, telling a stale view from any other failure. */
function failureDetail(e: unknown): string {
  return e instanceof StaleRevisionError
    ? 'The scenario changed elsewhere since the list was read. The list is read again.'
    : errorMessage(e);
}

/**
 * The Files panel on the backend: the listing (ListScenarioFiles), the editor's reads and saves,
 * uploads, new files and folders, renames, deletions with Undo and downloads. Every write carries
 * the revision its view read, through the scenario's shared revisions, and the listing is read
 * again after it. The backend cannot restore a deleted file, so a deletion keeps the bytes in this
 * tab first and Undo writes them again, as a new file: it is not executable, even if the deleted
 * one was. A rename waits for `saveCanvas`, which saves the canvas or rejects with why it cannot: the
 * backend updates only the nodes it has.
 */
export function useScenarioFiles(api: ScenarioFilesApi, saveCanvas: () => Promise<void>): ScenarioFiles {
  const toast = useToast();
  const resource = useResource(api.list);
  const { reload, data: listing } = resource;
  // Writes read the revision at the moment they run, not when the callbacks were made.
  const revision = useRef('');
  useEffect(() => {
    revision.current = listing?.revision ?? '';
  });
  // The text each open file was read or saved at: a save carries its revision.
  const texts = useRef(new Map<string, FileText>());
  // What Undo puts back, by path.
  const removed = useRef(new Map<string, Removed>());
  const [theirs, setTheirs] = useState<{ path: string; content: string }>();
  const [buffers, setBuffers] = useState<Readonly<Record<string, BufferState>>>({});

  /**
   * Runs a write at the listing's revision, says why when it fails, then reads the list again.
   * Rejects when it failed.
   */
  const mutate = useCallback(
    (what: string, run: (read: string) => Promise<unknown>): Promise<void> => {
      return run(revision.current)
        .then(
          () => undefined,
          (e: unknown) => {
            toast({ tone: 'danger', text: `Could not ${what}.`, detail: failureDetail(e) });
            throw e;
          },
        )
        .finally(reload);
    },
    [reload, toast],
  );

  const readFile = useCallback(
    async (path: string) => {
      const text = await api.read(path);
      texts.current.set(path, text);
      setTheirs(undefined);
      return text.content;
    },
    [api],
  );

  const onSave = useCallback(
    async (path: string, content: string) => {
      const base = texts.current.get(path);
      let saved: string;
      try {
        saved = await api.save(path, content, base?.revision ?? revision.current);
      } catch (e) {
        if (!(e instanceof StaleRevisionError)) throw e;
        // Something else changed: if this file is as it was read, the save goes on at the new revision.
        const disk = await api.read(path);
        texts.current.set(path, disk);
        if (disk.content !== base?.content) {
          setTheirs({ path, content: disk.content });
          throw new ApiError(`${path} changed elsewhere since you opened it.`, 'conflict');
        }
        saved = await api.save(path, content, disk.revision);
      }
      texts.current.set(path, { content, revision: saved });
      reload();
    },
    [api, reload],
  );

  /** What Undo needs of an entry about to be deleted: a folder, or a file's bytes when they fit. */
  const keep = async (path: string): Promise<Removed> => {
    const file = listing?.files.find((f) => f.path === path);
    if (!file) return 'folder';
    if (file.size > (listing?.maxFileBytes ?? 0)) return { lost: 'It is larger than an upload may be.' };
    try {
      return await api.download(path);
    } catch (e) {
      // It is still deleted, as asked; only Undo is lost.
      return { lost: `Its content could not be kept. ${errorMessage(e)}` };
    }
  };

  /** Runs a write nobody waits for: its failure is told, and the panel goes on. */
  const start = (what: string, run: (read: string) => Promise<unknown>) => {
    mutate(what, run).catch(() => undefined);
  };

  const panel: ScenarioFilesProps = {
    files: listing?.files ?? NO_FILES,
    folders: listing?.folders ?? [],
    loading: resource.status === 'loading',
    ...(resource.status === 'failed' && { error: resource.failure }),
    onRetry: reload,
    ...(listing && { maxUploadBytes: listing.maxFileBytes }),
    readFile,
    onSave,
    ...(theirs && { theirs }),
    onConflictSettled: () => {
      setTheirs(undefined);
    },
    onBufferChange: (path, state) => {
      setBuffers((b) => {
        if (b[path] === state) return b;
        const rest = Object.fromEntries(Object.entries(b).filter(([p]) => p !== path));
        return state ? { ...rest, [path]: state } : rest;
      });
    },
    onUpload: (folder, list) =>
      mutate(`upload to ${folderLabel(folder)}`, async (read) => {
        // One at a time: the shared revisions line them up anyway, and the first failure stops the rest.
        for (const file of list) await api.save(joinPath(folder, file.name), file, read);
      }),
    onCreateFile: (path) => {
      start(`create ${path}`, (read) => api.save(path, '', read));
    },
    onCreateFolder: (path) => {
      start(`create ${path}/`, (read) => api.makeFolder(path, read));
    },
    onRename: (from, to) => {
      start(`move ${from} to ${to}`, async (read) => {
        await saveCanvas();
        return api.rename(from, to, read);
      });
    },
    onDelete: (path) =>
      mutate(`delete ${path}`, async (read) => {
        const back = await keep(path);
        await api.remove(path, read);
        removed.current.set(path, back);
        // The bytes stay in memory only for the toasts still likely on screen.
        for (const old of [...removed.current.keys()].slice(0, -UNDO_KEPT)) removed.current.delete(old);
      }),
    onUndoDelete: (path) => {
      const back = removed.current.get(path);
      if (back === undefined) return;
      removed.current.delete(path);
      if (back !== 'folder' && !(back instanceof Blob)) {
        toast({ tone: 'danger', text: `Could not restore ${path}.`, detail: back.lost });
        return;
      }
      start(`restore ${path}`, (read) =>
        back === 'folder' ? api.makeFolder(path, read) : api.save(path, back, read),
      );
    },
    onDownload: (path) => {
      api.download(path).then(
        (blob) => {
          saveBlob(blob, baseName(path));
        },
        (e: unknown) => {
          toast({ tone: 'danger', text: `Could not download ${path}.`, detail: errorMessage(e) });
        },
      );
    },
  };

  const files = listing?.files;
  const paths = useMemo(() => (files ?? []).map((f) => f.path), [files]);
  return { panel, paths, buffers };
}
