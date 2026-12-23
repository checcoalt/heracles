import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Checkbox } from './Checkbox';

describe('Checkbox', () => {
  it('sets the indeterminate property, which has no attribute', () => {
    render(<Checkbox label="All nodes" indeterminate />);
    expect(screen.getByRole('checkbox', { name: 'All nodes' })).toHaveProperty('indeterminate', true);
  });
});
