import { count } from '../../format/plural';
import type { ImageUser, Role, VMImage } from './types';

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

/** Who uses one image. */
export interface ImageUse {
  users: readonly ImageUser[];
  /** Every node type and scenario was read, so nobody else uses it. */
  known: boolean;
}

/** Who among `all` names the image; `all` is undefined while it is not read. */
export function usageOf(name: string, all: readonly ImageUser[] | undefined): ImageUse {
  return {
    users: all?.filter((u) => u.images.includes(name)) ?? [],
    known: all !== undefined && !all.some((u) => u.loadError),
  };
}

/** The image, used as `by` says, passes the search and both filters. */
export function shows(
  i: VMImage,
  by: ImageUse,
  search: string,
  usable: UsableFilter,
  use: UseFilter,
): boolean {
  const q = search.trim().toLowerCase();
  if (q && !i.name.toLowerCase().includes(q) && !i.formatText.toLowerCase().includes(q)) return false;
  if (usable === 'none' ? !needsWork(i) : usable !== '' && !i.usableAs.includes(usable)) return false;
  if (use === '') return true;
  return use === 'used' ? by.users.length > 0 : by.users.length === 0 && by.known;
}

/** "2 node types and 3 scenarios". */
export function usersText(users: readonly ImageUser[]): string {
  const types = users.filter((u) => u.kind === 'nodeType').length;
  const scenarios = users.length - types;
  return [types && count(types, 'node type'), scenarios && count(scenarios, 'scenario')]
    .filter(Boolean)
    .join(' and ');
}

/** qemu-img makes a qcow2 disk of it, so Fix is the row's main action; an archive only has it in the menu. */
export function canConvert(i: VMImage): boolean {
  return i.fix === 'convert' || i.fix === 'flatten';
}
