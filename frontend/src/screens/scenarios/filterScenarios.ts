import type { ScenarioPhase, ScenarioSummary } from '../../features/scenarios/types';
import { compareNames } from '../../format/names';

export type ScenarioSort = 'updated' | 'name' | 'nodes';

export interface ScenarioQuery {
  /** Matched against name, id and description, case ignored. */
  search: string;
  /** Empty means any phase. */
  phases: readonly ScenarioPhase[];
  /** Library type ids the scenario must all contain. */
  types: readonly string[];
  sort: ScenarioSort;
}

/** The scenarios that match `q`, in its order: recently updated, by name, or most nodes first. */
export function filterScenarios(list: readonly ScenarioSummary[], q: ScenarioQuery): ScenarioSummary[] {
  const text = q.search.trim().toLowerCase();
  const nodes = (s: ScenarioSummary) => s.nodeTypes.reduce((n, t) => n + t.count, 0);
  return list
    .filter(
      (s) =>
        (text === '' || [s.name, s.id, s.description ?? ''].some((f) => f.toLowerCase().includes(text))) &&
        (q.phases.length === 0 || q.phases.includes(s.phase)) &&
        q.types.every((t) => s.nodeTypes.some((n) => n.type === t && n.count > 0)),
    )
    .sort((a, b) => {
      if (q.sort === 'name') return compareNames(a.name, b.name);
      if (q.sort === 'nodes') return nodes(b) - nodes(a) || compareNames(a.name, b.name);
      return b.updatedAt.localeCompare(a.updatedAt);
    });
}
