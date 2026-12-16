import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { FilterBar } from './FilterBar';

const base = {
  label: 'Filter scenarios',
  search: '',
  onSearch: () => undefined,
  searchLabel: 'Search',
  shown: 47,
  total: 47,
  noun: 'scenario',
};

describe('FilterBar', () => {
  it('counts the whole list when nothing narrows it, and has no Clear', () => {
    render(<FilterBar {...base} onClearAll={() => undefined} />);
    expect(screen.getByRole('status').textContent).toBe('47 scenarios');
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
  });

  it('says how many of the total match once narrowed, and clears everything', async () => {
    const onClearAll = vi.fn();
    const onRemove = vi.fn();
    render(
      <FilterBar
        {...base}
        search="swat"
        shown={3}
        active={[{ id: 's', kind: 'State', label: 'Running', onRemove }]}
        onClearAll={onClearAll}
      />,
    );
    expect(screen.getByRole('status').textContent).toBe('Showing 3 of 47 scenarios');
    await userEvent.click(screen.getByRole('button', { name: 'Remove State: Running' }));
    expect(onRemove).toHaveBeenCalledOnce();
    await userEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(onClearAll).toHaveBeenCalledOnce();
  });

  it('is a search landmark with the given name', () => {
    render(<FilterBar {...base} />);
    expect(screen.getByRole('search', { name: 'Filter scenarios' })).toBeTruthy();
  });

  it('only announces the count when the list below prints it', () => {
    const { container } = render(<FilterBar {...base} countVisible={false} />);
    expect(screen.getByRole('status').className).toBe('hs-visually-hidden');
    expect(container.querySelector('.hs-filterbar__foot')).toBeNull();
  });
});
