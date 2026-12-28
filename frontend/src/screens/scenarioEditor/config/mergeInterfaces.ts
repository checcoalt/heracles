import { same } from '../../../api/same';
import { mergeInterfaceLists } from '../../../api/topologyMerge';
import type { NodeInterface } from '../topology/types';

/** The interface as it is now, with the fields that differ between `base` and `mine` as mine has them. */
function withMine(base: NodeInterface | undefined, mine: NodeInterface, now: NodeInterface): NodeInterface {
  const was: Record<string, unknown> = { ...base };
  const is: Record<string, unknown> = { ...mine };
  const edited = [...new Set([...Object.keys(was), ...Object.keys(is)])].filter((k) => !same(was[k], is[k]));
  return { ...now, ...Object.fromEntries(edited.map((k) => [k, is[k]])) };
}

/**
 * The interfaces of a node edited from `base` to `mine` while they became `now`: each side's changes are
 * kept, mine where both changed a field. One a side removed goes, unless the other changed it.
 */
export function mergeInterfaces(
  base: readonly NodeInterface[],
  mine: readonly NodeInterface[],
  now: readonly NodeInterface[],
): NodeInterface[] {
  return mergeInterfaceLists(base, mine, now, (name, was, own, current) => {
    if (own && current) return { ...withMine(was, own, current), name };
    const left = own ?? current;
    return left && !same(left, was) ? { ...left, name } : undefined;
  });
}
