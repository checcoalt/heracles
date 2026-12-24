import { CHANGE_KIND } from '../vcs/vcsText';
import { count } from '../../../format/plural';
import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type DragEvent,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import { flushSync } from 'react-dom';
import { Button, Dialog, EmptyState, Skeleton, TextField, formatBytes, useToast } from '../../../components';
import {
  ChevronDownIcon,
  FileIcon,
  FolderIcon,
  FolderOpenIcon,
  NewFileIcon,
  NewFolderIcon,
  NextIcon,
  SearchIcon,
  UndoIcon,
  UploadIcon,
} from '../../../icons';
import { FileEditorLoader } from './FileEditorLoader';
import {
  baseName,
  buildTree,
  filesIn,
  filterTree,
  findNode,
  folderLabel,
  folderPaths,
  footerText,
  joinPath,
  nameProblem,
  namesIn,
  parentOf,
  usageSentence,
  visibleRows,
} from './tree';
import type { BufferState, ScenarioFile, TreeNode } from './types';
import './FilesPanel.css';
import { NoMatches } from '../../../features/lists/NoMatches';
import { useSlow } from '../../../hooks/useSlow';
import { LoadFailedNotice } from '../../../features/loading/LoadFailed';

/** The type a row carries while dragged inside the tree. */
const DRAG_TYPE = 'application/x-heracles-scenario-file';

/** The default upload limit, as the backend's: 16 MiB. */
const DEFAULT_LIMIT = 16 * 1024 * 1024;

export interface FilesPanelProps {
  /** The files under src/files, as ListScenarioFiles reports them. */
  files: readonly ScenarioFile[];
  /** Folders that exist on their own, empty ones included. */
  folders?: readonly string[];
  loading?: boolean;
  /** Why the files could not be listed; Retry calls `onRetry`. */
  error?: string;
  onRetry?: () => void;
  /** The scenario is deployed: the editor says when the nodes see an edit. */
  deployed?: boolean;
  /** The largest file an upload takes, in bytes. */
  maxUploadBytes?: number;
  /** Reads the text of a file for the editor (GetScenarioFile); a rejection shows its reason. */
  readFile: (path: string) => Promise<string>;
  /** Writes a file's text (PutScenarioFile). */
  onSave: (path: string, content: string) => Promise<void> | void;
  /** Uploads files into a folder, replacing those of the same name (UploadScenarioFile). */
  onUpload: (folder: string, files: readonly File[]) => void;
  onCreateFile: (path: string) => void;
  onCreateFolder: (path: string) => void;
  /** Renames or moves a file or folder (RenameScenarioFile). */
  onRename: (from: string, to: string) => void;
  onDelete: (path: string) => void;
  /** Undo on the toast after deleting an unused file or an empty folder. */
  onUndoDelete: (path: string) => void;
  /** Enter or a double click on a binary file. */
  onDownload: (path: string) => void;
  /** The Git letter of a file: open its change in Version control. */
  onShowChange: (path: string) => void;
  /** The other version of the open file, when a save met a change made elsewhere. */
  theirs?: { path: string; content: string };
  /** The user chose between the two versions: `theirs` goes. */
  onConflictSettled?: () => void;
  /** The unsaved work of the open file changed; undefined once clean or closed. */
  onBufferChange?: (path: string, state: BufferState | undefined) => void;
  /** How the panel starts, for returning users and stories. */
  initial?: { open?: readonly string[]; filter?: string; editing?: string };
}

/** The in-place name field: renaming an entry, or naming a new one in a folder. */
type NameEdit =
  | { mode: 'rename'; path: string; kind: TreeNode['kind'] }
  | { mode: 'create'; parent: string; kind: TreeNode['kind'] };

/** Files dragged over a folder: from the computer (an upload) or from the tree (a move). */
interface DropTarget {
  folder: string;
  /** Files from the computer; absent for a move inside the tree. */
  count?: number;
}

/** An upload waiting for the user to confirm it replaces files. */
interface PendingUpload {
  folder: string;
  files: readonly File[];
  conflicts: readonly string[];
}

/** The accessible name of a row: its name, its users, its size and its Git state. */
function rowLabel(node: TreeNode): string {
  if (node.kind === 'folder') return node.name;
  const f = node.file;
  const users = f.users?.length ? `used by ${f.users.map((u) => u.node).join(', ')}` : undefined;
  return [node.name, users, formatBytes(f.size), f.git && CHANGE_KIND[f.git].word.toLowerCase()]
    .filter(Boolean)
    .join(', ');
}

/** The number of files from the computer in a drag, or undefined for a drag that carries none. */
function draggedFiles(e: DragEvent): number | undefined {
  const types = [...e.dataTransfer.types];
  if (!types.includes('Files')) return undefined;
  const items = e.dataTransfer.items as DataTransferItemList | undefined;
  return items ? [...items].filter((i) => i.kind === 'file').length : e.dataTransfer.files.length;
}

/**
 * The Scenario files panel: the tree of src/files with what uses each file and its Git state, a
 * filter, upload, new file and folder, rename in place, drag to move, delete with a confirmation
 * when a node uses the file, and the file editor.
 */
export function FilesPanel({
  files,
  folders = [],
  loading = false,
  error,
  onRetry,
  deployed = false,
  maxUploadBytes = DEFAULT_LIMIT,
  readFile,
  onSave,
  onUpload,
  onCreateFile,
  onCreateFolder,
  onRename,
  onDelete,
  onUndoDelete,
  onDownload,
  onShowChange,
  theirs,
  onConflictSettled,
  onBufferChange,
  initial = {},
}: FilesPanelProps) {
  const toast = useToast();
  const errorId = useId();
  const treeRef = useRef<HTMLUListElement>(null);
  const uploadRef = useRef<HTMLInputElement>(null);
  const pendingFocus = useRef<string | undefined>(undefined);
  const skipBlur = useRef(false);
  const [query, setQuery] = useState(initial.filter ?? '');
  const [opened, setOpened] = useState<ReadonlySet<string>>(() => new Set(initial.open ?? []));
  const [focused, setFocused] = useState<string>();
  const [edit, setEdit] = useState<NameEdit>();
  const [editValue, setEditValue] = useState('');
  const [editError, setEditError] = useState<string>();
  const [drop, setDrop] = useState<DropTarget>();
  const [confirmDelete, setConfirmDelete] = useState<ScenarioFile>();
  const [pendingUpload, setPendingUpload] = useState<PendingUpload>();
  const [editing, setEditing] = useState<string | undefined>(initial.editing);
  const slow = useSlow(loading);

  const tree = useMemo(() => buildTree(files, folders), [files, folders]);
  const filtering = query.trim() !== '';
  const shown = useMemo(() => filterTree(tree, query), [tree, query]);
  // A filter keeps the folders of its matches open; creating opens the folder that gets the entry.
  const open = useMemo(() => {
    if (filtering) return new Set(folderPaths(shown));
    if (edit?.mode === 'create' && edit.parent) return new Set([...opened, edit.parent]);
    return opened;
  }, [filtering, shown, opened, edit]);
  const rows = visibleRows(shown, open);
  const active = rows.some((r) => r.node.path === focused) ? focused : rows[0]?.node.path;
  const currentFolder = (() => {
    const n = focused === undefined ? undefined : findNode(tree, focused);
    if (!n) return '';
    return n.kind === 'folder' ? n.path : parentOf(n.path);
  })();

  /** The tree item element of a path. */
  const itemAt = (path: string) =>
    [...(treeRef.current?.querySelectorAll<HTMLElement>('[role="treeitem"]') ?? [])].find(
      (el) => el.dataset.path === path,
    );

  // A rename, a creation or a deletion lands focus on a row the next listing brings.
  useEffect(() => {
    const path = pendingFocus.current;
    if (path === undefined) return;
    const el = itemAt(path);
    if (el) {
      pendingFocus.current = undefined;
      el.focus();
    }
  });

  /** Moves focus to a row now, rendering first when the row has just appeared. */
  const focusRow = (path: string) => {
    flushSync(() => {
      setFocused(path);
    });
    itemAt(path)?.focus();
  };

  const toggle = (path: string, to: boolean) => {
    setOpened((s) => {
      const next = new Set(s);
      if (to) next.add(path);
      else next.delete(path);
      return next;
    });
  };

  const openFile = (file: ScenarioFile) => {
    if (file.binary) onDownload(file.path);
    else setEditing(file.path);
  };

  const startRename = (node: TreeNode) => {
    setEdit({ mode: 'rename', path: node.path, kind: node.kind });
    setEditValue(node.name);
    setEditError(undefined);
  };

  const startCreate = (kind: TreeNode['kind']) => {
    setQuery('');
    setEdit({ mode: 'create', parent: currentFolder, kind });
    setEditValue('');
    setEditError(undefined);
  };

  const endEdit = (focusPath?: string) => {
    skipBlur.current = true;
    pendingFocus.current = focusPath;
    setEdit(undefined);
    setEditError(undefined);
  };

  /** Checks the name field; on Enter (or a valid blur) applies it. */
  const commitEdit = (fromBlur: boolean) => {
    if (!edit) return;
    const parent = edit.mode === 'rename' ? parentOf(edit.path) : edit.parent;
    const current = edit.mode === 'rename' ? baseName(edit.path) : undefined;
    const name = editValue.trim();
    // Leaving an empty new entry, or an unchanged name, is a cancel.
    if ((edit.mode === 'create' && !name && fromBlur) || name === current) {
      endEdit(edit.mode === 'rename' ? edit.path : undefined);
      return;
    }
    const problem = nameProblem(name, namesIn(tree, parent), parent, current);
    if (problem) {
      setEditError(problem);
      return;
    }
    const path = joinPath(parent, name);
    if (edit.mode === 'rename') onRename(edit.path, path);
    else if (edit.kind === 'file') onCreateFile(path);
    else onCreateFolder(path);
    endEdit(path);
  };

  const deleteNow = (path: string, what: string) => {
    const rowIndex = rows.findIndex((r) => r.node.path === path);
    const neighbor = rows[rowIndex + 1]?.node.path ?? rows[rowIndex - 1]?.node.path;
    pendingFocus.current = neighbor;
    onDelete(path);
    toast({
      tone: 'success',
      text: `Deleted ${what}`,
      action: {
        label: 'Undo',
        icon: UndoIcon,
        onClick: () => {
          onUndoDelete(path);
        },
      },
    });
  };

  const requestDelete = (node: TreeNode) => {
    if (node.kind === 'folder') {
      if (node.children.length > 0) {
        toast({
          tone: 'info',
          text: `${node.path}/ is not empty.`,
          detail: `Move or delete its ${count(node.children.length, 'entry', 'entries')} first.`,
        });
        return;
      }
      deleteNow(node.path, `${node.path}/`);
    } else if (node.file.users?.length) setConfirmDelete(node.file);
    else deleteNow(node.path, node.path);
  };

  const upload = (folder: string, list: readonly File[]) => {
    if (list.length === 0) return;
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
    const taken = namesIn(tree, folder);
    const conflicts = ok.map((f) => f.name).filter((n) => taken.includes(n));
    if (conflicts.length > 0) setPendingUpload({ folder, files: ok, conflicts });
    else finishUpload(folder, ok);
  };

  const finishUpload = (folder: string, list: readonly File[]) => {
    onUpload(folder, list);
    if (folder) toggle(folder, true);
    toast({ tone: 'success', text: `Uploaded ${count(list.length, 'file')} to ${folderLabel(folder)}` });
  };

  const move = (from: string, folder: string) => {
    const name = baseName(from);
    if (parentOf(from) === folder) return;
    if (folder === from || folder.startsWith(`${from}/`)) {
      toast({ tone: 'danger', text: `${from}/ cannot move into itself.` });
      return;
    }
    if (namesIn(tree, folder).includes(name)) {
      toast({
        tone: 'danger',
        text: `${folderLabel(folder)} already has an entry named ${name}.`,
        detail: 'Rename one of them first.',
      });
      return;
    }
    const to = joinPath(folder, name);
    pendingFocus.current = to;
    onRename(from, to);
    if (folder) toggle(folder, true);
  };

  // Drag and drop: every row is a target, a file standing for its folder; the list's empty room is
  // the top folder.
  const onDragOver = (e: DragEvent, folder: string) => {
    const count = draggedFiles(e);
    if (count === undefined && ![...e.dataTransfer.types].includes(DRAG_TYPE)) return;
    e.preventDefault();
    e.stopPropagation();
    e.dataTransfer.dropEffect = count === undefined ? 'move' : 'copy';
    if (drop?.folder !== folder || drop.count !== count)
      setDrop(count === undefined ? { folder } : { folder, count });
  };
  const onDrop = (e: DragEvent, folder: string) => {
    e.preventDefault();
    e.stopPropagation();
    setDrop(undefined);
    const from = e.dataTransfer.getData(DRAG_TYPE);
    if (from) move(from, folder);
    else upload(folder, [...e.dataTransfer.files]);
  };

  const onTreeKey = (e: KeyboardEvent<HTMLUListElement>) => {
    const target = e.target as HTMLElement;
    if (target.getAttribute('role') !== 'treeitem') return;
    const at = rows.findIndex((r) => r.node.path === target.dataset.path);
    const row = rows[at];
    if (!row) return;
    const { node } = row;
    const isOpen = node.kind === 'folder' && open.has(node.path);
    const go = (i: number) => {
      const next = rows[Math.max(0, Math.min(rows.length - 1, i))];
      if (next) focusRow(next.node.path);
    };
    switch (e.key) {
      case 'ArrowDown':
        go(at + 1);
        break;
      case 'ArrowUp':
        go(at - 1);
        break;
      case 'Home':
        go(0);
        break;
      case 'End':
        go(rows.length - 1);
        break;
      case 'ArrowRight':
        if (node.kind !== 'folder') return;
        if (!isOpen) toggle(node.path, true);
        else if (node.children.length > 0) go(at + 1);
        break;
      case 'ArrowLeft':
        if (isOpen && !filtering) toggle(node.path, false);
        else if (parentOf(node.path)) focusRow(parentOf(node.path));
        break;
      case 'Enter':
        if (node.kind === 'folder') {
          if (!filtering) toggle(node.path, !isOpen);
        } else openFile(node.file);
        break;
      case 'F2':
        startRename(node);
        break;
      case 'Delete':
        requestDelete(node);
        break;
      default:
        return;
    }
    e.preventDefault();
  };

  /** The in-place field for a rename or a new entry. */
  const nameField = (label: string) => (
    <span className="sc-files__rename">
      <span className={editError ? 'hs-control is-invalid' : 'hs-control'}>
        <input
          aria-label={label}
          aria-invalid={editError ? true : undefined}
          aria-describedby={editError ? errorId : undefined}
          value={editValue}
          // The field replaces the row's name, so it takes focus as it appears.
          autoFocus
          onFocus={(e) => {
            skipBlur.current = false;
            // The name without its extension, as file managers select it.
            const dot = e.currentTarget.value.lastIndexOf('.');
            e.currentTarget.setSelectionRange(
              0,
              dot > 0 && edit?.kind === 'file' ? dot : e.currentTarget.value.length,
            );
          }}
          onChange={(e) => {
            setEditValue(e.target.value);
          }}
          onBlur={() => {
            if (!skipBlur.current) commitEdit(true);
          }}
          onKeyDown={(e) => {
            // The tree's keys and the editor's Esc stay out of the field.
            e.stopPropagation();
            if (e.key === 'Enter') {
              e.preventDefault();
              commitEdit(false);
            } else if (e.key === 'Escape') {
              e.preventDefault();
              endEdit(edit?.mode === 'rename' ? edit.path : undefined);
            }
          }}
        />
      </span>
      {editError && (
        <span className="sc-files__error" id={errorId}>
          {editError}
        </span>
      )}
    </span>
  );

  /** The row of a new entry being named, at the top of its folder. */
  const newRow = (parent: string, level: number) =>
    edit?.mode === 'create' && edit.parent === parent ? (
      <li role="treeitem" className="sc-files__item" aria-level={level} aria-label={`New ${edit.kind}`}>
        <div className="sc-files__row" style={{ '--sc-files-level': level } as CSSProperties}>
          <span className="sc-files__chev" />
          {edit.kind === 'folder' ? (
            <FolderIcon className="hs-icon sc-files__icon" aria-hidden />
          ) : (
            <FileIcon className="hs-icon sc-files__icon" aria-hidden />
          )}
          {nameField(`Name of the new ${edit.kind} in ${folderLabel(parent)}`)}
        </div>
      </li>
    ) : null;

  /** One tree item, a folder with its open children or a file with its marks. */
  const item = (node: TreeNode, level: number): ReactNode => {
    const isOpen = node.kind === 'folder' && open.has(node.path);
    const renaming = edit?.mode === 'rename' && edit.path === node.path;
    const dropHere = drop?.folder === (node.kind === 'folder' ? node.path : null);
    const targetFolder = node.kind === 'folder' ? node.path : parentOf(node.path);
    const file = node.kind === 'file' ? node.file : undefined;
    return (
      <li
        key={node.path}
        role="treeitem"
        className={`sc-files__item${dropHere ? ' is-drop-target' : ''}`}
        aria-label={rowLabel(node)}
        aria-level={level}
        aria-expanded={node.kind === 'folder' ? isOpen : undefined}
        aria-selected={node.path === active}
        tabIndex={node.path === active ? 0 : -1}
        data-path={node.path}
        onFocus={(e) => {
          if (e.target === e.currentTarget) setFocused(node.path);
        }}
      >
        <div
          className="sc-files__row"
          style={{ '--sc-files-level': level } as CSSProperties}
          draggable={!renaming}
          onClick={(e) => {
            // A click in the name field edits the name; it does not select the row.
            if ((e.target as HTMLElement).closest('input')) return;
            focusRow(node.path);
            if (node.kind === 'folder' && !filtering) toggle(node.path, !isOpen);
          }}
          onDoubleClick={() => {
            if (file) openFile(file);
          }}
          onDragStart={(e) => {
            e.dataTransfer.setData(DRAG_TYPE, node.path);
            e.dataTransfer.effectAllowed = 'move';
          }}
          onDragOver={(e) => {
            onDragOver(e, targetFolder);
          }}
          onDrop={(e) => {
            onDrop(e, targetFolder);
          }}
        >
          <span className="sc-files__chev" aria-hidden>
            {node.kind === 'folder' &&
              (isOpen ? <ChevronDownIcon className="hs-icon" /> : <NextIcon className="hs-icon" />)}
          </span>
          {node.kind === 'folder' ? (
            isOpen ? (
              <FolderOpenIcon className="hs-icon sc-files__icon" aria-hidden />
            ) : (
              <FolderIcon className="hs-icon sc-files__icon" aria-hidden />
            )
          ) : (
            <FileIcon className="hs-icon sc-files__icon" aria-hidden />
          )}
          {renaming ? (
            nameField(`New name for ${node.name}`)
          ) : (
            <span className="sc-files__name">{node.name}</span>
          )}
          {file && !renaming && (
            <span className="sc-files__marks">
              {file.users?.map((u) => (
                <span key={u.node} className="sc-files__user" aria-hidden>
                  {u.node}
                </span>
              ))}
              <span className="sc-files__size" aria-hidden>
                {formatBytes(file.size)}
              </span>
              {file.git ? (
                <button
                  type="button"
                  className={`sc-files__git sc-files__git--${file.git}`}
                  tabIndex={-1}
                  aria-label={`${CHANGE_KIND[file.git].word}: show the change since the last commit`}
                  data-tip={CHANGE_KIND[file.git].word}
                  onClick={(e) => {
                    e.stopPropagation();
                    onShowChange(file.path);
                  }}
                >
                  {CHANGE_KIND[file.git].letter}
                </button>
              ) : (
                <span className="sc-files__git" aria-hidden />
              )}
            </span>
          )}
        </div>
        {node.kind === 'folder' && isOpen && (
          <ul role="group" className="sc-files__group">
            {newRow(node.path, level + 1)}
            {node.children.map((c) => item(c, level + 1))}
          </ul>
        )}
      </li>
    );
  };

  const editingFile = editing === undefined ? undefined : files.find((f) => f.path === editing);
  const empty = files.length === 0 && folders.length === 0 && edit === undefined;
  const matching = filesIn(shown).length;

  if (error)
    return (
      <div className="sc-files">
        <LoadFailedNotice what="the scenario's files" reason={error} onRetry={onRetry} />
      </div>
    );

  if (loading)
    return (
      <div className="sc-files" aria-busy>
        <p className="hs-visually-hidden" role="status">
          Loading files
        </p>
        {slow && (
          <div className="sc-files__skeleton">
            {[0.6, 0.8, 0.5, 0.7, 0.4].map((w, i) => (
              <Skeleton key={i} width={w} />
            ))}
          </div>
        )}
      </div>
    );

  return (
    <div
      className={`sc-files${drop?.folder === '' ? ' is-drop-target' : ''}`}
      onDragOver={(e) => {
        onDragOver(e, '');
      }}
      onDragLeave={(e) => {
        // Leaving the panel, not moving between its rows.
        if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget)))
          setDrop(undefined);
      }}
      onDrop={(e) => {
        onDrop(e, '');
      }}
    >
      <div className="sc-files__bar">
        {!empty && (
          <Button label="Upload" size="sm" icon={UploadIcon} onClick={() => uploadRef.current?.click()} />
        )}
        <Button
          label="New file"
          size="sm"
          icon={NewFileIcon}
          onClick={() => {
            startCreate('file');
          }}
        />
        <Button
          label="New folder"
          size="sm"
          icon={NewFolderIcon}
          onClick={() => {
            startCreate('folder');
          }}
        />
        <input
          ref={uploadRef}
          type="file"
          multiple
          hidden
          aria-hidden
          tabIndex={-1}
          onChange={(e) => {
            upload(currentFolder, [...(e.target.files ?? [])]);
            e.target.value = '';
          }}
        />
      </div>
      {!empty && (
        <TextField
          label="Filter by name"
          hideLabel
          size="sm"
          type="search"
          placeholder="Filter by name"
          prefix={<SearchIcon className="hs-icon" aria-hidden />}
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Escape' && query) {
              e.preventDefault();
              e.stopPropagation();
              setQuery('');
            }
          }}
        />
      )}

      <p className="sc-files__drop" role="status">
        {drop?.count !== undefined &&
          `Drop to upload ${count(drop.count, 'file')} into ${folderLabel(drop.folder)}`}
      </p>

      {empty ? (
        <EmptyState
          compact
          icon={FolderIcon}
          title="No files yet"
          actions={
            <Button
              label="Upload files"
              variant="primary"
              icon={UploadIcon}
              onClick={() => uploadRef.current?.click()}
            />
          }
        >
          Scripts, PLC programs, configurations and captures the nodes use live here, in src/files/. Upload
          them, drop them here, or create a new file.
        </EmptyState>
      ) : (
        <>
          {filtering && matching === 0 ? (
            <NoMatches
              what="files"
              query={query}
              compact
              onClear={() => {
                setQuery('');
              }}
            />
          ) : (
            <ul
              ref={treeRef}
              className="sc-files__tree"
              role="tree"
              aria-label="Files in src/files"
              onKeyDown={onTreeKey}
            >
              {newRow('', 1)}
              {shown.map((n) => item(n, 1))}
            </ul>
          )}
          <p className="sc-files__footer" aria-live="polite">
            {footerText(files, matching, filtering)}
          </p>
        </>
      )}

      {confirmDelete && (
        <Dialog
          open
          size="sm"
          title={`Delete ${baseName(confirmDelete.path)}?`}
          onClose={() => {
            setConfirmDelete(undefined);
          }}
          footer={(close) => (
            <>
              <Button label="Cancel" onClick={close} data-autofocus />
              <Button
                label="Delete"
                variant="danger"
                onClick={() => {
                  const f = confirmDelete;
                  setConfirmDelete(undefined);
                  deleteNow(f.path, f.path);
                }}
              />
            </>
          )}
        >
          {(confirmDelete.users ?? []).map((u) => (
            <p key={u.node}>
              {usageSentence(u)} After deleting, {u.node} will not deploy until you pick another {u.as}.
            </p>
          ))}
          <p>It stays in the scenario&apos;s Git history.</p>
        </Dialog>
      )}

      {pendingUpload && (
        <Dialog
          open
          size="sm"
          title={
            pendingUpload.conflicts.length === 1
              ? `Replace ${pendingUpload.conflicts[0] ?? ''}?`
              : `Replace ${String(pendingUpload.conflicts.length)} files?`
          }
          onClose={() => {
            setPendingUpload(undefined);
          }}
          footer={(close) => (
            <>
              <Button label="Cancel" onClick={close} data-autofocus />
              <Button
                label="Replace"
                variant="primary"
                onClick={() => {
                  const p = pendingUpload;
                  setPendingUpload(undefined);
                  finishUpload(p.folder, p.files);
                }}
              />
            </>
          )}
        >
          <p>
            {folderLabel(pendingUpload.folder)} already has {pendingUpload.conflicts.join(', ')}. The upload
            replaces {pendingUpload.conflicts.length === 1 ? 'it' : 'them'}; the old{' '}
            {pendingUpload.conflicts.length === 1 ? 'version stays' : 'versions stay'} in the scenario&apos;s
            Git history.
          </p>
        </Dialog>
      )}

      {editingFile && (
        <FileEditorLoader
          key={editingFile.path}
          file={editingFile}
          readFile={readFile}
          deployed={deployed}
          {...(theirs?.path === editingFile.path && { theirs: theirs.content })}
          onClose={() => {
            pendingFocus.current = editingFile.path;
            setEditing(undefined);
          }}
          onSave={(content) => onSave(editingFile.path, content)}
          {...(onConflictSettled && { onConflictSettled })}
          onWorkChange={(state) => onBufferChange?.(editingFile.path, state)}
        />
      )}
    </div>
  );
}
