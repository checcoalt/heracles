import type { ChangeKind, VcsBranch } from './types';
import { count } from '../../../format/plural';

/** The letter and the word of each kind of change. */
export const CHANGE_KIND: Record<ChangeKind, { letter: string; word: string }> = {
  modified: { letter: 'M', word: 'Modified' },
  added: { letter: 'A', word: 'Added' },
  deleted: { letter: 'D', word: 'Deleted' },
  renamed: { letter: 'R', word: 'Renamed' },
};

/** Where a branch lives, as the branch menu says it. */
export function branchWhere(b: VcsBranch, hasRemote: boolean): string {
  if (b.role === 'base') return hasRemote ? 'base, on GitHub' : 'base';
  if (b.localOnly > 0) return `${count(b.localOnly, 'commit')} only here`;
  return b.onGitHub ? 'on GitHub' : 'only here';
}

/** "14:02", the time of day a check happened. */
export function clockTime(d: Date): string {
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

/** Why a new branch name is refused, or undefined when Git takes it. */
export function branchNameProblem(name: string, taken: readonly string[]): string | undefined {
  const n = name.trim();
  if (!n) return 'Enter a name for the branch.';
  if (/[\s~^:?*[\\]/.test(n) || n.includes('..') || n.includes('//') || n.includes('@{'))
    return 'Use letters, digits, - _ . and /, with no spaces and no two dots in a row.';
  if (/^[-/.]|[/.]$|\.lock$/.test(n)) return 'Start and end the name with a letter or a digit.';
  if (taken.includes(n)) return `There is already a branch named ${n}.`;
  return undefined;
}
