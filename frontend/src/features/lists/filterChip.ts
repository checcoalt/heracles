import type { ActiveFilter, SelectOption } from '../../components';

/** The chip of a filter in effect, named by its option; none while `value` is empty. */
export function filterChip(
  id: string,
  kind: string,
  value: string,
  options: readonly SelectOption[],
  onRemove: () => void,
): ActiveFilter[] {
  if (value === '') return [];
  return [{ id, kind, label: options.find((o) => o.value === value)?.label ?? value, onRemove }];
}
