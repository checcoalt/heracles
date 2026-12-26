import type { CustomNodeType, Runtime } from '../../features/nodeTypes/types';
import { compareNames } from '../../format/names';

/** The function filter that hides nothing; an empty one selects the types without a category. */
export const ANY_FUNCTION = 'any';

/** What the list shows: search text, runtime and function filters. */
export interface NodeTypeFilter {
  search: string;
  runtime: '' | Runtime;
  category: string;
}

/**
 * The types that match `f`, by name. Search looks in names, ids and descriptions; one that cannot be
 * used has no known runtime or function, so neither filter hides it.
 */
export function filterNodeTypes(types: readonly CustomNodeType[], f: NodeTypeFilter): CustomNodeType[] {
  const words = f.search.toLowerCase().split(/\s+/).filter(Boolean);
  return types
    .filter((t) => (f.runtime && !t.loadError ? t.runtime === f.runtime : true))
    .filter((t) => (f.category === ANY_FUNCTION || t.loadError ? true : t.category === f.category))
    .filter((t) => {
      const text = `${t.name} ${t.id} ${t.description}`.toLowerCase();
      return words.every((w) => text.includes(w));
    })
    .sort((a, b) => compareNames(a.name, b.name));
}
