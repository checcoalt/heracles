import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { colorCategory, compareCategories } from './categories';
import { CategoryMix, countFitting } from './CategoryMix';

describe('CategoryMix', () => {
  it('lists the counts with their category names, in display order, zeros left out', () => {
    render(
      <CategoryMix
        counts={[
          { category: 'attack', count: 1 },
          { category: 'field', count: 3 },
          { category: 'network', count: 0 },
        ]}
      />,
    );
    const items = within(screen.getByRole('list', { name: 'Nodes by category' })).getAllByRole('listitem');
    expect(items.map((i) => i.textContent)).toEqual(['Field3', 'Attack1']);
  });

  it('says No nodes when there are none', () => {
    render(<CategoryMix counts={[]} />);
    expect(screen.getByText('No nodes')).toBeTruthy();
  });

  it('draws unknown categories as tools and sorts them last', () => {
    expect(colorCategory('field')).toBe('field');
    expect(colorCategory('lab')).toBe('custom');
    expect(['lab', 'attack', 'field'].sort(compareCategories)).toEqual(['field', 'attack', 'lab']);
  });
});

describe('countFitting', () => {
  // Items 50 px wide, 10 px gaps, "+N more" 60 px wide.
  const widths = [50, 50, 50, 50, 50, 50, 50];

  it('keeps every item when they fit', () => {
    expect(countFitting(widths.slice(0, 3), 60, 200, 10, 1)).toBe(3);
  });

  it('folds the rest into +N more, which must fit too', () => {
    // 200 px: three items a line; two lines hold six slots, the sixth is "+N more".
    expect(countFitting(widths, 60, 200, 10, 2)).toBe(5);
    expect(countFitting(widths, 60, 200, 10, 1)).toBe(2);
  });

  it('can fold everything when even one item and the note do not fit', () => {
    expect(countFitting(widths, 60, 70, 10, 1)).toBe(0);
  });
});
