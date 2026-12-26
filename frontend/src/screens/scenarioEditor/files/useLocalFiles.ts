import { useRef, useState } from 'react';
import type { FilesPanelProps } from './FilesPanel';
import { joinPath, parentOf, ROOT } from './tree';
import type { ScenarioFile } from './types';

/** What a deletion took, so Undo can put it back. */
interface Removed {
  files: ScenarioFile[];
  folders: string[];
}

/** Whether `path` is `root` or inside it. */
function under(path: string, root: string): boolean {
  return path === root || path.startsWith(`${root}/`);
}

/** `path` moved from under `from` to under `to`. */
function moved(path: string, from: string, to: string): string {
  return under(path, from) ? `${to}${path.slice(from.length)}` : path;
}

/**
 * The file panel's data and callbacks kept in this browser tab, for stories and the app until the
 * management API is wired: creating, renaming, moving, deleting with undo, uploading and saving
 * all change local state only.
 */
export function useLocalFiles(
  initialFiles: readonly ScenarioFile[],
  initialFolders: readonly string[] = [],
  initialContents: Readonly<Record<string, string>> = {},
): Pick<
  FilesPanelProps,
  | 'files'
  | 'folders'
  | 'readFile'
  | 'onSave'
  | 'onUpload'
  | 'onCreateFile'
  | 'onCreateFolder'
  | 'onRename'
  | 'onDelete'
  | 'onUndoDelete'
> {
  const [files, setFiles] = useState<readonly ScenarioFile[]>(initialFiles);
  const [folders, setFolders] = useState<readonly string[]>(initialFolders);
  const [contents, setContents] = useState<Readonly<Record<string, string>>>(initialContents);
  const removed = useRef(new Map<string, Removed>());

  return {
    files,
    folders,
    readFile: (path) => Promise.resolve(contents[path] ?? ''),
    onSave: (path, content) => {
      setContents((c) => ({ ...c, [path]: content }));
      setFiles((fs) =>
        fs.map((f) =>
          f.path === path
            ? { ...f, size: new Blob([content]).size, git: f.git === 'added' ? 'added' : 'modified' }
            : f,
        ),
      );
    },
    onUpload: (folder, list) => {
      const added = list.map((file): ScenarioFile => ({
        path: joinPath(folder, file.name),
        size: file.size,
        binary: !file.type.startsWith('text/'),
        git: 'added',
      }));
      setFiles((fs) => [...fs.filter((f) => !added.some((a) => a.path === f.path)), ...added]);
    },
    onCreateFile: (path, content = '') => {
      setFiles((fs) => [...fs, { path, size: new Blob([content]).size, git: 'added' }]);
      setContents((c) => ({ ...c, [path]: content }));
    },
    onCreateFolder: (path) => {
      setFolders((ds) => [...ds, path]);
    },
    onRename: (from, to) => {
      setFiles((fs) =>
        fs.map((f) =>
          under(f.path, from) ? { ...f, path: moved(f.path, from, to), git: f.git ?? 'modified' } : f,
        ),
      );
      setFolders((ds) => ds.map((d) => moved(d, from, to)));
      setContents((c) => Object.fromEntries(Object.entries(c).map(([p, v]) => [moved(p, from, to), v])));
    },
    onDelete: (path) => {
      removed.current.set(path, {
        files: files.filter((f) => under(f.path, path)),
        folders: folders.filter((d) => under(d, path)),
      });
      setFiles((fs) => fs.filter((f) => !under(f.path, path)));
      // The folder a file leaves stays, even when it is now empty.
      setFolders((ds) => {
        const parent = parentOf(path);
        const rest = ds.filter((d) => !under(d, path));
        return parent !== ROOT && !rest.includes(parent) ? [...rest, parent] : rest;
      });
    },
    onUndoDelete: (path) => {
      const back = removed.current.get(path);
      if (!back) return;
      removed.current.delete(path);
      setFiles((fs) => [...fs, ...back.files]);
      setFolders((ds) => [...ds, ...back.folders]);
    },
  };
}
