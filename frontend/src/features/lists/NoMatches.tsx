import type { ReactNode } from 'react';
import { Button, EmptyState } from '../../components';
import { SearchIcon } from '../../icons';

export interface NoMatchesProps {
  /** What the list holds, plural, as the title names it: "scenarios", "VM images". */
  what: string;
  /** Removes whatever hides the items. */
  onClear: () => void;
  /** The search text, for a list that only has a search: the title quotes it. */
  query?: string;
  /** How many items the search and the filters hide, when the list knows. */
  hidden?: number;
  /** Inside a panel or a table rather than a page. */
  compact?: boolean;
  /** Advice in place of the standard line, for a search that needs its own. */
  children?: ReactNode;
}

/**
 * A list with items, none of which pass the search or the filters: the same title, advice and way
 * out everywhere. A list with nothing at all is a different state, with its own EmptyState.
 */
export function NoMatches({ what, onClear, query, hidden, compact = false, children }: NoMatchesProps) {
  const searchOnly = query !== undefined;
  const advice =
    hidden !== undefined
      ? `${String(hidden)} ${hidden === 1 ? 'is' : 'are'} hidden by the search or the filters.`
      : searchOnly
        ? 'Check the spelling or try other words.'
        : 'Change the search or remove a filter.';
  return (
    <EmptyState
      icon={SearchIcon}
      compact={compact}
      title={searchOnly ? `No ${what} match "${query.trim()}"` : `No ${what} match these filters`}
      actions={
        <Button
          label={searchOnly ? 'Clear search' : 'Clear filters'}
          {...(compact && { size: 'sm' as const })}
          onClick={onClear}
        />
      }
    >
      {children ?? advice}
    </EmptyState>
  );
}
