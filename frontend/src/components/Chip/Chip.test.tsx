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

  it('as a toggle is a pressed button with its description', async () => {
    const onToggle = vi.fn();
    render(<Chip label="NET_RAW" pressed={false} onToggle={onToggle} description="Raw sockets" />);
    const button = screen.getByRole('button', { name: 'NET_RAW', pressed: false });
    expect(button.getAttribute('aria-describedby')).toBeTruthy();
    expect(screen.getByText('Raw sockets').id).toBe(button.getAttribute('aria-describedby'));
    await userEvent.click(button);
    expect(onToggle).toHaveBeenCalledWith(true);
  });

  it('a pressed toggle turns off', async () => {
    const onToggle = vi.fn();
    render(<Chip label="NET_RAW" pressed onToggle={onToggle} />);
    await userEvent.click(screen.getByRole('button', { name: 'NET_RAW', pressed: true }));
    expect(onToggle).toHaveBeenCalledWith(false);
  });
});
