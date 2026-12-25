import { count } from '../../format/plural';
import type { RunPhase, RunState, WidthClass } from './types';

/** The phases in which the scenario holds containers, so its topology cannot change. */
const DEPLOYED: ReadonlySet<RunPhase> = new Set(['starting', 'running', 'pausing', 'paused', 'stopping']);

/** Whether the scenario is deployed, or on its way in or out. */
export function isDeployed(phase: RunPhase): boolean {
  return DEPLOYED.has(phase);
}

/** "3 tabs", "1 tab". */
function tabs(n: number): string {
  return count(n, 'tab');
}

/** The one line the closed terminal dock shows: what is happening, or what will appear there. */
export function terminalSummary(run: RunState, tabCount: number): string {
  switch (run.phase) {
    case 'starting':
      return run.progress
        ? `Deploying, ${String(run.progress.done)} of ${String(run.progress.total)} nodes`
        : 'Deploying';
    case 'running':
      return `Running, ${tabs(tabCount)}`;
    case 'pausing':
      return 'Pausing';
    case 'paused':
      return `Paused, ${tabs(tabCount)}`;
    case 'stopping':
      return 'Stopping';
    case 'failed':
      return run.failure
        ? `${run.failure.title} Open the terminal for the log.`
        : 'The last run failed. Open the terminal for the log.';
    case 'stopped':
      return tabCount > 0
        ? `Stopped, ${tabs(tabCount)} from the last run`
        : 'No deployment yet. Build and deploy logs, node logs and shells open here.';
  }
}

/** Editor widths, in em of the editor's own text, where the side panels change how they share. */
const COMPACT_EM = 36;
const EXPANDED_EM = 48;
const LARGE_EM = 68;

/**
 * The width class of an editor `width` px wide at `emPx` px per em. Large docks the library and
 * the right panel together; expanded docks one of them at a time; medium lays them over the canvas;
 * compact does the same and shows the header's actions as icons, as at 400% zoom.
 */
export function widthClassFor(width: number, emPx: number): WidthClass {
  const em = width / emPx;
  if (em >= LARGE_EM) return 'large';
  if (em >= EXPANDED_EM) return 'expanded';
  return em >= COMPACT_EM ? 'medium' : 'compact';
}

/** Whether the library shows, given what the user asked for and the panel open on the right. */
export function libraryShown(widthClass: WidthClass, libraryOpen: boolean, panelOpen: boolean): boolean {
  return libraryOpen && (widthClass === 'large' || !panelOpen);
}
