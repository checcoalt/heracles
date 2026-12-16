import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { NoMatches } from './NoMatches';

describe('NoMatches', () => {
  it('names the filters and clears them', async () => {
    const onClear = vi.fn();
    render(<NoMatches what="scenarios" onClear={onClear} />);
    expect(screen.getByText('No scenarios match these filters')).toBeTruthy();
    expect(screen.getByText('Change the search or remove a filter.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(onClear).toHaveBeenCalledOnce();
  });

  it('quotes the search of a list that only has one', () => {
    render(<NoMatches what="files" query=" plc " onClear={vi.fn()} />);
    expect(screen.getByText('No files match "plc"')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Clear search' })).toBeTruthy();
  });

  it('says how many items are hidden when the list knows', () => {
    const { rerender } = render(<NoMatches what="runs" hidden={1} onClear={vi.fn()} />);
    expect(screen.getByText('1 is hidden by the search or the filters.')).toBeTruthy();
    rerender(<NoMatches what="runs" hidden={4} onClear={vi.fn()} />);
    expect(screen.getByText('4 are hidden by the search or the filters.')).toBeTruthy();
  });
});
