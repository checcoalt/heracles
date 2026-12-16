import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Checkbox } from './Checkbox';

describe('Checkbox', () => {
  it('sets the indeterminate property, which has no attribute', () => {
    render(<Checkbox label="All nodes" indeterminate />);
    expect(screen.getByRole('checkbox', { name: 'All nodes' })).toHaveProperty('indeterminate', true);
  });

  it('is disabled with its reason as the visible description', () => {
    render(<Checkbox label="engineering-ws" disabledReason="Restart it from its console." />);
    expect(screen.getByRole('checkbox', { name: /engineering-ws/ })).toHaveProperty('disabled', true);
    expect(screen.getByText('Restart it from its console.')).toBeTruthy();
  });
});
