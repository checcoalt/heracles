import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { Switch } from './Switch';

describe('Switch', () => {
  it('turns on at once when the change succeeds', async () => {
    render(<Switch label="Show the minimap" defaultChecked={false} onToggle={() => Promise.resolve()} />);
    const sw = screen.getByRole('switch', { name: 'Show the minimap' });
    await userEvent.click(sw);
    expect(sw).toHaveProperty('checked', true);
  });

  it('goes back and says why when the change fails', async () => {
    render(
      <Switch
        label="Record packets"
        defaultChecked={false}
        onToggle={() => Promise.reject(new Error('The node is not running.'))}
      />,
    );
    const sw = screen.getByRole('switch', { name: 'Record packets' });
    await userEvent.click(sw);
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', 'The node is not running.');
    expect(sw).toHaveProperty('checked', false);
    expect(sw.getAttribute('aria-describedby')).toBe(screen.getByRole('alert').id);
  });
});
