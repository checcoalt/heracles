import type { ReactNode } from 'react';
import { Button } from '../Button';
import { Chip } from '../Chip';
import { TextField } from '../TextField';
import { SearchIcon } from '../../icons';
import './FilterBar.css';

export interface ActiveFilter {
  id: string;
  /** What the filter is about: "State", "Contains". */
  kind: string;
  label: string;
  onRemove: () => void;
}

export interface FilterBarProps {
  /** The search region's name: "Filter scenarios". */
  label: string;
  search: string;
  onSearch: (text: string) => void;
  searchLabel: string;
  searchPlaceholder?: string;
  /** Filter controls after the search, such as a Select or a MultiCombobox. */
  filters?: ReactNode;
  /** The sort control, last in the row. */
  sort?: ReactNode;
  /** Every filter in effect, the search excluded, as removable chips. */
  active?: readonly ActiveFilter[];
  /** Clears the search and every filter. */
  onClearAll?: () => void;
  shown: number;
  total: number;
  /** The noun for the count, singular: "scenario". */
  noun: string;
  /** Its plural when it is not the noun with an s. */
  nounPlural?: string;
  /**
   * Shows the count. Set false when the list under it prints its own (a Table's bar): the count is
   * then only announced, so screen readers still hear how many results a filter leaves.
   */
  countVisible?: boolean;
}

/**
 * Search, filters and sort over one list, with the filters in effect as chips and the number of
 * results, which is announced politely as it changes.
 */
export function FilterBar({
  label,
  search,
  onSearch,
  searchLabel,
  searchPlaceholder,
  filters,
  sort,
  active = [],
  onClearAll,
  shown,
  total,
  noun,
  nounPlural = `${noun}s`,
  countVisible = true,
}: FilterBarProps) {
  const narrowed = search.trim() !== '' || active.length > 0;
  const count = (
    <p className={countVisible ? 'hs-filterbar__count' : 'hs-visually-hidden'} role="status">
      {narrowed
        ? `Showing ${String(shown)} of ${String(total)} ${total === 1 ? noun : nounPlural}`
        : `${String(total)} ${total === 1 ? noun : nounPlural}`}
    </p>
  );
  const chips = active.length > 0 || (narrowed && onClearAll);
  return (
    <div className="hs-filterbar" role="search" aria-label={label}>
      <div className="hs-filterbar__row">
        <div className="hs-filterbar__search">
          <TextField
            label={searchLabel}
            type="search"
            autoComplete="off"
            placeholder={searchPlaceholder}
            prefix={<SearchIcon className="hs-icon" aria-hidden />}
            value={search}
            onChange={(e) => {
              onSearch(e.target.value);
            }}
          />
        </div>
        {filters}
        {sort && <div className="hs-filterbar__sort">{sort}</div>}
      </div>
      {!countVisible && count}
      {(countVisible || chips) && (
        <div className="hs-filterbar__foot">
          {countVisible && count}
          {active.length > 0 && (
            <ul className="hs-filterbar__active" aria-label="Filters in effect">
              {active.map((f) => (
                <li key={f.id}>
                  <Chip kind={f.kind} label={f.label} onRemove={f.onRemove} />
                </li>
              ))}
            </ul>
          )}
          {narrowed && onClearAll && (
            <Button label="Clear filters" variant="ghost" size="sm" onClick={onClearAll} />
          )}
        </div>
      )}
    </div>
  );
}
