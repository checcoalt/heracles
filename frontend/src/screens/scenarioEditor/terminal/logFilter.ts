import { startedNode } from '../../../api/run';
import type { LogLevel, LogLine } from '../../../components';
import type { LevelFilter } from './types';

const RANK: Record<LogLevel, number> = { trace: 0, debug: 1, info: 2, warn: 3, error: 4 };
const FLOOR: Record<LevelFilter, number> = { all: 0, info: 2, warn: 3, error: 4 };

/** The level filter's choices, in the words of the backend console. */
export const LEVEL_OPTIONS: readonly { value: LevelFilter; label: string }[] = [
  { value: 'all', label: 'All levels' },
  { value: 'info', label: 'INFO and up' },
  { value: 'warn', label: 'WARN and up' },
  { value: 'error', label: 'ERROR only' },
];

/** The step id of the networks row of the Deploy tab. */
export const NETWORKS_STEP = 'networks';

/** The node a line is about: the backend names it as `node X started`, `node "X"` or `guest "X"`. */
export function lineNode(line: LogLine): string | undefined {
  return startedNode(line) ?? /\b(?:node|guest) "([^"]+)"/.exec(line.message)?.[1];
}

/** Whether a line belongs to a deploy step: the node's own lines, or the network lines. */
export function inStep(line: LogLine, step: string): boolean {
  if (step !== NETWORKS_STEP) return lineNode(line) === step;
  return lineNode(line) === undefined && /\bnetwork\b/i.test(line.message);
}

/** What a structured log shows: a level floor, one component, one deploy step. */
export interface LineFilter {
  level: LevelFilter;
  /** "" for all components. */
  component: string;
  /** "" for no step. */
  step: string;
}

/** The lines a filter keeps, and how many the level and component filters hide. */
export function filterLines(
  lines: readonly LogLine[],
  filter: LineFilter,
): { lines: readonly LogLine[]; hidden: number } {
  const floor = FLOOR[filter.level];
  let hidden = 0;
  const kept = lines.filter((l) => {
    // The step chip says itself what it hides; the count is about level and component.
    if (filter.step !== '' && !inStep(l, filter.step)) return false;
    const shown = RANK[l.level] >= floor && (filter.component === '' || l.component === filter.component);
    if (!shown) hidden += 1;
    return shown;
  });
  return { lines: kept, hidden };
}

/** The components present in a log, sorted, for the component filter. */
export function componentsOf(lines: readonly LogLine[]): string[] {
  return [...new Set(lines.flatMap((l) => (l.component ? [l.component] : [])))].sort();
}

/** The warnings and errors of a log, counted on its tab and on the closed bar. */
export function problemCounts(lines: readonly LogLine[]): { warnings: number; errors: number } {
  let warnings = 0;
  let errors = 0;
  for (const l of lines) {
    if (l.level === 'warn') warnings += 1;
    else if (l.level === 'error') errors += 1;
  }
  return { warnings, errors };
}

/** "2 warnings", "1 error", "14 lines". */
export function countOf(n: number, noun: string): string {
  return `${String(n)} ${noun}${n === 1 ? '' : 's'}`;
}
