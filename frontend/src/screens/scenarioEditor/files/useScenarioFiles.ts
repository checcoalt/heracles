import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useToast } from '../../../components';
import { saveBlob } from '../../../api/download';
import { ApiError } from '../../../api/errors';
import {
  StaleRevisionError,
  isImagePath,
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
type Removed = { kind: 'file'; content: Blob } | { kind: 'folder' } | { kind: 'lost'; reason: string };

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
  /** Whether a picture is among the files, for the Image tool. */
  hasImages: boolean;
  /** The open editor's unsaved work by path, for UpdateEditingSession. */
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
 * tab first and Undo uploads them again.
 */
export function useScenarioFiles(api: ScenarioFilesApi): ScenarioFiles {
  const toast = useToast();
  const load = useCallback(async () => {
    const [listing, limit] = await Promise.all([api.list(), api.limit()]);
    return { listing, limit };
  }, [api]);
  const resource = useResource(load);
  const { reload } = resource;
  const listing: FileListing | undefined = resource.data?.listing;
  // Writes read the revision at the moment they run, not when the callbacks were made.
  const revision = useRef('');
  useEffect(() => {
    revision.current = listing?.revision ?? '';
  });
  // The text each open file was read or saved at: a save carries its revision.
  const texts = useRef(new Map<string, FileText>());
  // Each deletion, settled once it is done, with what Undo puts back.
  const removed = useRef(new Map<string, Promise<Removed>>());
  const [theirs, setTheirs] = useState<{ path: string; content: string }>();
  const [buffers, setBuffers] = useState<Readonly<Record<string, BufferState>>>({});

  /**
   * Runs a write at the listing's revision, says why when it fails, then reads the list again.
   * Settles with what the write returned, or rejects once the failure is told.
   */
  const mutate = useCallback(
    <T>(what: string, run: (read: string) => Promise<T>): Promise<T> => {
      const done = run(revision.current);
      done
        .catch((e: unknown) => {
          toast({ tone: 'danger', text: `Could not ${what}.`, detail: failureDetail(e) });
        })
        .finally(reload);
      return done;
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
  const keep = async (path: string, folder: boolean, size?: number, limit?: number): Promise<Removed> => {
    if (folder) return { kind: 'folder' };
    if (size !== undefined && limit !== undefined && size > limit)
      return { kind: 'lost', reason: 'It is larger than an upload may be.' };
    try {
      return { kind: 'file', content: await api.download(path) };
    } catch (e) {
      // It is still deleted, as asked; only Undo is lost.
      return { kind: 'lost', reason: `Its content could not be kept. ${errorMessage(e)}` };
    }
  };

  const panel: ScenarioFilesProps = {
    files: listing?.files ?? NO_FILES,
    folders: listing?.folders ?? [],
    loading: resource.status === 'loading',
    ...(resource.status === 'failed' && { error: resource.failure }),
    onRetry: reload,
    ...(resource.data?.limit !== undefined && { maxUploadBytes: resource.data.limit }),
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
    onUpload: (folder, list) => {
      void mutate(`upload to ${folderLabel(folder)}`, async (read) => {
        // One at a time: the shared revisions line them up anyway, and the first failure stops the rest.
        for (const file of list) await api.upload(joinPath(folder, file.name), file, read);
      });
    },
    onCreateFile: (path) => {
      void mutate(`create ${path}`, (read) => api.save(path, '', read));
    },
    onCreateFolder: (path) => {
      void mutate(`create ${path}/`, (read) => api.makeFolder(path, read));
    },
    onRename: (from, to) => {
      void mutate(`move ${from} to ${to}`, (read) => api.rename(from, to, read));
    },
    onDelete: (path) => {
      const file = listing?.files.find((f) => f.path === path);
      const limit = resource.data?.limit;
      const deletion = mutate(`delete ${path}`, async (read): Promise<Removed> => {
        const back = await keep(path, file === undefined, file?.size, limit);
        await api.remove(path, read);
        return back;
      });
      removed.current.set(path, deletion);
      // The bytes stay in memory only for the toasts still likely on screen.
      for (const old of [...removed.current.keys()].slice(0, -UNDO_KEPT)) removed.current.delete(old);
    },
    onUndoDelete: (path) => {
      const deletion = removed.current.get(path);
      removed.current.delete(path);
      // A deletion that failed told why already, and left the file where it was.
      deletion?.then(
        (back) => {
          if (back.kind === 'lost') {
            toast({ tone: 'danger', text: `Could not restore ${path}.`, detail: back.reason });
            return;
          }
          void mutate(`restore ${path}`, (read) =>
            back.kind === 'folder' ? api.makeFolder(path, read) : api.upload(path, back.content, read),
          );
        },
        () => undefined,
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
  return { panel, paths, hasImages: paths.some(isImagePath), buffers };
}
