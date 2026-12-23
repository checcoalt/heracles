import type { Role, VMImage } from './types';

/** The roles in the order the page shows them, with their words. */
export const ROLE_TEXT: Record<Role, { label: string; filter: string }> = {
  disk: { label: 'Disk', filter: 'Disks' },
  kernel: { label: 'Kernel', filter: 'Kernels' },
  usb: { label: 'USB', filter: 'USB images' },
};

/** The Usable as filter: a role, or the files that need work. */
export type UsableFilter = '' | Role | 'none';

/** The Use filter. */
export type UseFilter = '' | 'used' | 'unused';

/** The file needs work before a vm node can use it. */
export function needsWork(i: VMImage): boolean {
  return i.usableAs.length === 0;
}

/** The image passes the search and both filters. */
export function shows(i: VMImage, search: string, usable: UsableFilter, use: UseFilter): boolean {
  const q = search.trim().toLowerCase();
  if (q && !i.name.toLowerCase().includes(q) && !i.formatText.toLowerCase().includes(q)) return false;
  if (usable === 'none' ? !needsWork(i) : usable !== '' && !i.usableAs.includes(usable)) return false;
  if (use === 'used' && i.usedBy.length === 0) return false;
  return !(use === 'unused' && i.usedBy.length > 0);
}

/** Why `name` cannot be an image's file name, or undefined when it can. */
export function nameProblem(name: string, taken: readonly string[]): string | undefined {
  if (name.trim() === '') return 'Enter a file name.';
  if (name !== name.trim()) return 'Remove the spaces at the start or the end.';
  if (name.includes('/') || name.includes('\\')) return 'Use a file name without folders.';
  if (name.startsWith('.')) return 'A name cannot start with a dot.';
  if (taken.includes(name))
    return `${name} is already in the library. Choose another name or delete that one first.`;
  return undefined;
}

/** "2 node types and 3 scenarios", what a delete breaks. */
export function usersText(i: VMImage): string {
  const types = i.usedBy.filter((u) => u.kind === 'nodeType').length;
  const scenarios = i.usedBy.length - types;
  const part = (n: number, one: string) => `${String(n)} ${one}${n === 1 ? '' : 's'}`;
  return [types && part(types, 'node type'), scenarios && part(scenarios, 'scenario')]
    .filter(Boolean)
    .join(' and ');
}

/** qemu-img makes a qcow2 disk of it, so Fix is the row's main action; an archive only has it in the menu. */
export function canConvert(i: VMImage): boolean {
  return i.fix === 'convert' || i.fix === 'flatten';
}
