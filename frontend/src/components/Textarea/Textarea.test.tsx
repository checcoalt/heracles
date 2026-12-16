import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { Textarea } from './Textarea';

function Harness({ onSubmit }: { onSubmit: () => void }) {
  const [v, setV] = useState('');
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit();
      }}
    >
      <Textarea
        label="Notes"
        value={v}
        limit={25}
        onChange={(e) => {
          setV(e.target.value);
        }}
      />
    </form>
  );
}

describe('Textarea', () => {
  it('counts, announces only near and past the limit, and never cuts', async () => {
    render(<Harness onSubmit={() => undefined} />);
    const box = screen.getByRole('textbox', { name: 'Notes' });
    await userEvent.type(box, 'abc');
    // 22 left is far from the limit: nothing is announced yet.
    expect(screen.getByRole('status').textContent).toBe('');
    await userEvent.type(box, 'defg');
    expect(screen.getByRole('status').textContent).toBe('18 characters left');
    await userEvent.type(box, ' and more than enough');
    expect((box as HTMLTextAreaElement).value).toHaveLength(28);
    expect(screen.getByRole('status').textContent).toBe('3 characters over the limit');
  });

  it('submits its form with Ctrl+Enter', async () => {
    const onSubmit = vi.fn();
    render(<Harness onSubmit={onSubmit} />);
    await userEvent.type(screen.getByRole('textbox'), 'hi{Control>}{Enter}{/Control}');
    expect(onSubmit).toHaveBeenCalledOnce();
  });
});
