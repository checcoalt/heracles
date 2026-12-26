import { count } from '../../../format/plural';
import type { FileUser, ScenarioFile, TreeNode } from './types';
import { compareNames } from '../../../format/names';

/** The path of src/files itself, the top of the tree. */
export const ROOT = 'files';

/** The folder a path sits in, ROOT at the top. */
export function parentOf(path: string): string {
  return path.slice(0, path.lastIndexOf('/'));
}

/** The last part of a path. */
export function baseName(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1);
}

/** A path inside a folder. */
export function joinPath(folder: string, name: string): string {
  return `${folder}/${name}`;
}

/** A folder as the panel writes it: "src/files/plc/". */
export function folderLabel(folder: string): string {
  return `src/${folder}/`;
}

/** Folders first, then files, each by name as people sort them. */
function compareNodes(a: TreeNode, b: TreeNode): number {
  if (a.kind !== b.kind) return a.kind === 'folder' ? -1 : 1;
  return compareNames(a.name, b.name);
}

/**
 * The tree of src/files from the files and the folders that exist on their own (empty ones).
 * Folders on a file's path exist whether listed or not.
 */
export function buildTree(files: readonly ScenarioFile[], folders: readonly string[] = []): TreeNode[] {
  const root: TreeNode[] = [];
  const byPath = new Map<string, TreeNode[]>([[ROOT, root]]);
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
    folder === ROOT
      ? nodes
      : (() => {
          const n = findNode(nodes, folder);
          return n?.kind === 'folder' ? n.children : [];
        })();
  return list.map((n) => n.name);
}

/**
 * Why the panel does not send a new name for an entry of `folder`, or undefined when it does: the
 * names a commit would refuse are the backend's to refuse. `current` is the entry's own name, which
 * it may keep.
 */
export function nameProblem(
  name: string,
  taken: readonly string[],
  folder: string,
  current?: string,
): string | undefined {
  const n = name.trim();
  if (!n) return 'Enter a name.';
  if (n.includes('/')) return 'A name cannot contain a slash. Drag the entry onto a folder to move it.';
  if (n !== current && taken.some((t) => t.toLowerCase() === n.toLowerCase()))
    return `${folderLabel(folder)} already has an entry named ${n}.`;
  return undefined;
}

/** Whether a folder of the tree has nothing in it. */
export function hasEmptyFolder(nodes: readonly TreeNode[]): boolean {
  return nodes.some((n) => n.kind === 'folder' && (n.children.length === 0 || hasEmptyFolder(n.children)));
}

/** The footer line under the tree: counts, or how many match the filter. */
export function footerText(tree: readonly TreeNode[], matching: number, filtering: boolean): string {
  const all = filesIn(tree);
  if (filtering)
    return matching === 0
      ? `No file matches. Esc clears the filter.`
      : `${String(matching)} of ${count(all.length, 'file')} ${matching === 1 ? 'matches' : 'match'}. Esc clears the filter.`;
  const used = all.filter((f) => (f.users?.length ?? 0) > 0).length;
  const changes = all.filter((f) => f.git).length;
  const committed = changes === 0 ? 'Everything is committed.' : `${count(changes, 'change')} not committed.`;
  const empty = hasEmptyFolder(tree) ? ' Version control does not keep an empty folder.' : '';
  return `${count(all.length, 'file')}, ${String(used)} in use. ${committed}${empty}`;
}

/** What a file is to a user of it, and what stops working once it is deleted. */
export function usageSentence(u: FileUser): string {
  if (u.verb === 'shows') return 'The canvas shows it as a picture, which stays blank after deleting.';
  return `${u.node} ${u.verb} it as its ${u.as}. After deleting, ${u.node} will not deploy until you pick another ${u.as}.`;
}
