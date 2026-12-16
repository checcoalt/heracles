import type { CustomNodeType, Runtime } from '../../features/nodeTypes/types';

/** What the list shows: search text, runtime and function filters. */
export interface NodeTypeFilter {
  search: string;
  runtime: '' | Runtime;
  category: string;
}

/** The types that match `f`, by name. Search looks in names, ids and descriptions. */
export function filterNodeTypes(types: readonly CustomNodeType[], f: NodeTypeFilter): CustomNodeType[] {
  const words = f.search.toLowerCase().split(/\s+/).filter(Boolean);
  return types
    .filter((t) => (f.runtime ? t.runtime === f.runtime : true))
    .filter((t) => (f.category ? t.category === f.category : true))
    .filter((t) => {
      const text = `${t.name} ${t.id} ${t.description}`.toLowerCase();
      return words.every((w) => text.includes(w));
    })
    .sort((a, b) => a.name.localeCompare(b.name));
}
