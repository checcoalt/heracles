import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { SaveBar } from './SaveBar';

describe('SaveBar', () => {
  it('counts the changes and calls each action', async () => {
    const onSave = vi.fn();
    const onDiscard = vi.fn();
    const onReview = vi.fn();
    render(
      <SaveBar
        count={2}
        hint="Applies after a restart."
        onSave={onSave}
        onDiscard={onDiscard}
        onReview={onReview}
      />,
    );
    expect(screen.getByRole('region', { name: 'Unsaved changes' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toBe('2 unsaved changes');
    await userEvent.click(screen.getByRole('button', { name: 'Review changes' }));
    await userEvent.click(screen.getByRole('button', { name: 'Discard' }));
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(onReview).toHaveBeenCalledOnce();
    expect(onDiscard).toHaveBeenCalledOnce();
    expect(onSave).toHaveBeenCalledOnce();
  });

  it('is not shown without changes', () => {
    const { container } = render(<SaveBar count={0} onSave={vi.fn()} onDiscard={vi.fn()} />);
    expect(container.firstChild).toBeNull();
  });

  it('says it is saving and hides Discard while busy', () => {
    render(<SaveBar count={1} busy onSave={vi.fn()} onDiscard={vi.fn()} />);
    expect(screen.getByRole('status').textContent).toBe('Saving 1 change');
    expect(screen.queryByRole('button', { name: 'Discard' })).toBeNull();
  });

  it('keeps showing after a failed save even with no count', () => {
    render(<SaveBar count={0} error={<p>Refused</p>} onSave={vi.fn()} onDiscard={vi.fn()} />);
    expect(screen.getByText('Refused')).toBeTruthy();
  });
});
