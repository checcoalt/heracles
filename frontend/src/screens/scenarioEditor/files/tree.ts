import type { GitMark, ScenarioFile, TreeNode } from './types';

/** The folder a path sits in, "" for the top of src/files. */
export function parentOf(path: string): string {
  const i = path.lastIndexOf('/');
  return i < 0 ? '' : path.slice(0, i);
}

/** The last part of a path. */
export function baseName(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1);
}

/** A path inside a folder; the top folder is "". */
export function joinPath(folder: string, name: string): string {
  return folder ? `${folder}/${name}` : name;
}

/** A folder as the panel writes it, with a trailing slash; the top is "src/files/". */
export function folderLabel(folder: string): string {
  return folder ? `${folder}/` : 'src/files/';
}

/** Folders first, then files, each by name as people sort them. */
function compareNodes(a: TreeNode, b: TreeNode): number {
  if (a.kind !== b.kind) return a.kind === 'folder' ? -1 : 1;
  return a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' });
}

/**
 * The tree of src/files from the files and the folders that exist on their own (empty ones).
 * Folders on a file's path exist whether listed or not.
 */
export function buildTree(files: readonly ScenarioFile[], folders: readonly string[] = []): TreeNode[] {
  const root: TreeNode[] = [];
  const byPath = new Map<string, TreeNode[]>([['', root]]);
  const folder = (path: string): TreeNode[] => {
    const known = byPath.get(path);
    if (known) return known;
    const children: TreeNode[] = [];
    folder(parentOf(path)).push({ kind: 'folder', path, name: baseName(path), children });
    byPath.set(path, children);
    return children;
  };
  folders.forEach(folder);
  for (const file of files)
    folder(parentOf(file.path)).push({ kind: 'file', path: file.path, name: baseName(file.path), file });
  const sort = (nodes: TreeNode[]) => {
    nodes.sort(compareNodes);
    nodes.forEach((n) => {
      if (n.kind === 'folder') sort(n.children);
    });
  };
  sort(root);
  return root;
}

/** The tree with only the files whose name holds `query` (any case), and the folders on their way. */
export function filterTree(nodes: readonly TreeNode[], query: string): TreeNode[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...nodes];
  return nodes.flatMap((n): TreeNode[] => {
    if (n.kind === 'file') return n.name.toLowerCase().includes(q) ? [n] : [];
    const children = filterTree(n.children, q);
    return children.length > 0 ? [{ ...n, children }] : [];
  });
}

/** Every folder path in a tree. */
export function folderPaths(nodes: readonly TreeNode[]): string[] {
  return nodes.flatMap((n) => (n.kind === 'folder' ? [n.path, ...folderPaths(n.children)] : []));
}

/** Every file in a tree. */
export function filesIn(nodes: readonly TreeNode[]): ScenarioFile[] {
  return nodes.flatMap((n) => (n.kind === 'file' ? [n.file] : filesIn(n.children)));
}

/** A row the keyboard can reach: a node whose folders above are all open. */
export interface VisibleRow {
  node: TreeNode;
  level: number;
}

/** The rows in screen order, the children of open folders only. */
export function visibleRows(nodes: readonly TreeNode[], open: ReadonlySet<string>, level = 1): VisibleRow[] {
  return nodes.flatMap((node) => [
    { node, level },
    ...(node.kind === 'folder' && open.has(node.path) ? visibleRows(node.children, open, level + 1) : []),
  ]);
}

/** The node at a path, if the tree has it. */
export function findNode(nodes: readonly TreeNode[], path: string): TreeNode | undefined {
  for (const n of nodes) {
    if (n.path === path) return n;
    if (n.kind === 'folder' && path.startsWith(`${n.path}/`)) return findNode(n.children, path);
  }
  return undefined;
}

/** The names already taken in a folder. */
export function namesIn(nodes: readonly TreeNode[], folder: string): string[] {
  const list =
    folder === ''
      ? nodes
      : (() => {
          const n = findNode(nodes, folder);
          return n?.kind === 'folder' ? n.children : [];
        })();
  return list.map((n) => n.name);
}

/**
 * Why a new name for an entry of `folder` is refused, or undefined when it is fine. `current` is
 * the entry's own name, which it may keep.
 */
export function nameProblem(
  name: string,
  taken: readonly string[],
  folder: string,
  current?: string,
): string | undefined {
  const n = name.trim();
  if (!n) return 'Enter a name.';
  if (n.includes('/') || n.includes('\\'))
    return 'A name cannot contain a slash. Drag the entry onto a folder to move it.';
  if (n === '.' || n === '..') return 'Choose a name other than . or ..';
  if (n !== current && taken.some((t) => t.toLowerCase() === n.toLowerCase()))
    return `${folderLabel(folder)} already has an entry named ${n}.`;
  return undefined;
}

/** The letter, word and tone of a Git mark. */
export const GIT_MARK: Record<GitMark, { letter: string; word: string }> = {
  modified: { letter: 'M', word: 'Modified' },
  added: { letter: 'A', word: 'Added' },
  deleted: { letter: 'D', word: 'Deleted' },
};

/** "1 file", "8 files". */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${String(n)} ${n === 1 ? one : many}`;
}

/** The footer line under the tree: counts, or how many match the filter. */
export function footerText(all: readonly ScenarioFile[], matching: number, filtering: boolean): string {
  if (filtering)
    return matching === 0
      ? `No file matches. Esc clears the filter.`
      : `${String(matching)} of ${plural(all.length, 'file')} ${matching === 1 ? 'matches' : 'match'}. Esc clears the filter.`;
  const used = all.filter((f) => (f.users?.length ?? 0) > 0).length;
  const changes = all.filter((f) => f.git).length;
  const committed =
    changes === 0 ? 'Everything is committed.' : `${plural(changes, 'change')} not committed.`;
  return `${plural(all.length, 'file')}, ${String(used)} used by nodes. ${committed}`;
}

/** The sentence that says what a node does with a file: "plant-1 runs it as its plant script." */
export function usageSentence(u: { node: string; verb: string; as: string }): string {
  return `${u.node} ${u.verb} it as its ${u.as}.`;
}
