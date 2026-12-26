import { count } from '../../../format/plural';
import type { Problem } from '../types';

/** The problems that block the deploy, and the warnings, which do not. */
export function bySeverity(problems: readonly Problem[]): { errors: Problem[]; warnings: Problem[] } {
  return {
    errors: problems.filter((p) => p.severity === 'error'),
    warnings: problems.filter((p) => p.severity === 'warning'),
  };
}

/** "2 problems block the deploy". */
export function errorsNote(n: number): string {
  return `${count(n, 'problem')} ${n === 1 ? 'blocks' : 'block'} the deploy`;
}

/** "1 warning does not block the deploy". */
export function warningsNote(n: number): string {
  return `${count(n, 'warning')} ${n === 1 ? 'does' : 'do'} not block the deploy`;
}

/** "Checked after the last save, 10:42." */
export function checkedNote(at: Date | undefined): string {
  if (!at) return 'Checked after the last save.';
  const hh = String(at.getHours()).padStart(2, '0');
  const mm = String(at.getMinutes()).padStart(2, '0');
  return `Checked after the last save, ${hh}:${mm}.`;
}
