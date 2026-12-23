import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { Switch } from './Switch';

/** A page that owns the state and can put it back. */
function Page() {
  const [on, setOn] = useState(false);
  return (
    <>
      <Switch label="Show the minimap" checked={on} onToggle={setOn} />
      <button
        type="button"
        onClick={() => {
          setOn(false);
        }}
      >
        Discard
      </button>
    </>
  );
}

describe('Switch', () => {
  it('turns on at once, and follows the page when it puts the state back', async () => {
    render(<Page />);
    const sw = screen.getByRole('switch', { name: 'Show the minimap' });
    await userEvent.click(sw);
    expect(sw).toHaveProperty('checked', true);
    await userEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(sw).toHaveProperty('checked', false);
  });

  it('goes back and says why when the change fails', async () => {
    render(
      <Switch
        label="Record packets"
        checked={false}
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
