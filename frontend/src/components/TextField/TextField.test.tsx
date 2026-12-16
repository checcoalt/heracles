import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { TextField } from './TextField';

describe('TextField', () => {
  it('labels the input and describes it with the hint', () => {
    render(<TextField label="Scenario name" hint="Lowercase letters." />);
    const input = screen.getByRole('textbox', { name: 'Scenario name' });
    expect(input.getAttribute('aria-describedby')).toBeTruthy();
    expect(screen.getByText('Lowercase letters.').id).toBe(input.getAttribute('aria-describedby'));
  });

  it('shows the error in place of the hint and marks the input invalid', () => {
    render(<TextField label="Scenario name" hint="Lowercase letters." error="Use lowercase only." />);
    const input = screen.getByRole('textbox', { name: 'Scenario name' });
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(screen.queryByText('Lowercase letters.')).toBeNull();
    expect(screen.getByText('Use lowercase only.').id).toBe(input.getAttribute('aria-describedby'));
  });

  it('says why it is disabled', () => {
    render(<TextField label="Image" disabledReason="Stop the scenario to change the image." />);
    expect(screen.getByRole('textbox', { name: 'Image' })).toHaveProperty('disabled', true);
    expect(screen.getByText('Stop the scenario to change the image.')).toBeTruthy();
  });

  it('marks optional fields, never required ones', () => {
    render(<TextField label="Description" optional />);
    expect(screen.getByText('(optional)')).toBeTruthy();
  });

  it('has a small size and a label for screen readers only', () => {
    const { container } = render(<TextField label="Search the log" size="sm" hideLabel />);
    expect(container.querySelector('.hs-control--sm')).toBeTruthy();
    expect(container.querySelector('label')?.className).toContain('hs-visually-hidden');
    expect(screen.getByLabelText('Search the log')).toBeTruthy();
  });
});
