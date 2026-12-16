import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { RadioGroup } from './RadioGroup';

const OPTIONS = [
  { value: 'a', label: 'Containers' },
  { value: 'b', label: 'Virtual machines', disabledReason: 'Needs a host with KVM.' },
  { value: 'c', label: 'Lab hardware' },
];

describe('RadioGroup', () => {
  it('is a named group whose options share one name', () => {
    render(<RadioGroup legend="Run nodes as" options={OPTIONS} value="a" onChange={() => undefined} />);
    expect(screen.getByRole('group', { name: 'Run nodes as' })).toBeTruthy();
    const names = new Set(screen.getAllByRole('radio').map((r) => r.getAttribute('name')));
    expect(names.size).toBe(1);
  });

  it('reports the chosen value and skips unavailable options', async () => {
    const onChange = vi.fn();
    render(<RadioGroup legend="Run nodes as" options={OPTIONS} value="a" onChange={onChange} />);
    await userEvent.click(screen.getByRole('radio', { name: /Lab hardware/ }));
    expect(onChange).toHaveBeenCalledWith('c');
    expect(screen.getByRole('radio', { name: /Virtual machines/ })).toHaveProperty('disabled', true);
  });

  it('describes the group with its error', () => {
    render(
      <RadioGroup
        legend="Run nodes as"
        options={OPTIONS}
        value=""
        onChange={() => undefined}
        error="Choose one."
      />,
    );
    const group = screen.getByRole('group', { name: 'Run nodes as' });
    expect(screen.getByText('Choose one.').id).toBe(group.getAttribute('aria-describedby'));
  });
});
