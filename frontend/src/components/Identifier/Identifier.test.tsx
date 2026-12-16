import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { Identifier } from './Identifier';

describe('Identifier', () => {
  it('copies the whole value even when truncated', async () => {
    const user = userEvent.setup();
    const value = 'ghcr.io/heracles/openplc-runner@sha256:4f2a9c0d17be';
    render(<Identifier value={value} truncate />);
    await user.click(screen.getByRole('button', { name: `Copy ${value}` }));
    expect(await navigator.clipboard.readText()).toBe(value);
    expect(screen.getByRole('status').textContent).toBe('Copied');
  });

  it('keeps the full value for screen readers when truncated', () => {
    render(<Identifier value="abcdefghijklmnopqrstuvwxyz" truncate keep={4} copy={false} />);
    expect(screen.getByText('abcdefghijklmnopqrstuvwxyz')).toBeTruthy();
  });
});
