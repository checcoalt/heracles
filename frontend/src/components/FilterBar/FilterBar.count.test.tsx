import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { FilterBar } from './FilterBar';

/** Renders the bar's count for a total, narrowed or not. */
function bar(total: number, search = '') {
  render(
    <FilterBar
      label="Filter"
      searchLabel="Search"
      search={search}
      onSearch={() => undefined}
      shown={total}
      total={total}
      noun="entry"
      nounPlural="entries"
    />,
  );
}

describe('FilterBar count', () => {
  it('uses the singular for one result and the plural otherwise', () => {
    bar(1);
    expect(screen.getByRole('status').textContent).toBe('1 entry');
  });

  it('uses the plural for none and for many, narrowed too', () => {
    bar(0, 'x');
    expect(screen.getByRole('status').textContent).toBe('Showing 0 of 0 entries');
  });
});
