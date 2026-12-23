import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { Chip } from './Chip';

describe('Chip', () => {
  it('names the remove button with the kind and the value', async () => {
    const onRemove = vi.fn();
    render(<Chip kind="Contains" label="OpenPLC" onRemove={onRemove} />);
    await userEvent.click(screen.getByRole('button', { name: 'Remove Contains: OpenPLC' }));
    expect(onRemove).toHaveBeenCalledOnce();
  });

  it('has no button when it cannot be removed', () => {
    render(<Chip label="OpenPLC" />);
    expect(screen.queryByRole('button')).toBeNull();
  });
});
