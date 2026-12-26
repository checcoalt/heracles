import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { Combobox } from './Combobox';
import type { ComboOption } from './useListbox';

const NODES: ComboOption[] = [
  { id: 'plc-1', label: 'plc-1', group: 'Control' },
  { id: 'plc-2', label: 'plc-2', group: 'Control' },
  { id: 'plc-3', label: 'plc-3', group: 'Control', disabledReason: 'Not running' },
  { id: 'hist', label: 'historian', group: 'Services' },
];

function Harness() {
  const [v, setV] = useState<string | null>(null);
  return (
    <>
      <Combobox label="Target" noun="node" options={NODES} value={v} onChange={setV} />
      <span data-testid="v">{String(v)}</span>
      <button
        type="button"
        onClick={() => {
          setV('plc-2');
        }}
      >
        Reset
      </button>
    </>
  );
}

// jsdom never shows a popover, so options are queried with hidden: true.
describe('Combobox', () => {
  it('filters, moves with the arrows and chooses with Enter', async () => {
    render(<Harness />);
    const input = screen.getByRole('combobox');
    await userEvent.type(input, 'plc');
    expect(screen.getAllByRole('option', { hidden: true }).map((o) => o.textContent)).toEqual([
      'plc-1',
      'plc-2',
      'plc-3Not running',
    ]);
    await userEvent.keyboard('{ArrowDown}{ArrowDown}');
    expect(input.getAttribute('aria-activedescendant')).toContain('plc-2');
    await userEvent.keyboard('{Enter}');
    expect(screen.getByTestId('v').textContent).toBe('plc-2');
    expect((input as HTMLInputElement).value).toBe('plc-2');
  });

  it('closes on Esc, then clears on a second Esc', async () => {
    render(<Harness />);
    const input = screen.getByRole('combobox');
    await userEvent.type(input, 'his');
    expect(input.getAttribute('aria-expanded')).toBe('true');
    await userEvent.keyboard('{Escape}');
    expect(input.getAttribute('aria-expanded')).toBe('false');
    expect((input as HTMLInputElement).value).toBe('his');
    await userEvent.keyboard('{Escape}');
    expect((input as HTMLInputElement).value).toBe('');
  });

  it('refuses an unavailable option and names unknown text on leaving', async () => {
    render(<Harness />);
    const input = screen.getByRole('combobox');
    await userEvent.type(input, 'plc-3');
    await userEvent.click(screen.getByRole('option', { name: /plc-3/, hidden: true }));
    expect(screen.getByTestId('v').textContent).toBe('null');
    expect(screen.getByRole('status').textContent).toContain('cannot be chosen');
    await userEvent.clear(input);
    await userEvent.type(input, 'plcx');
    await userEvent.tab();
    expect(screen.getByText('No node named "plcx". Choose one from the list.')).toBeTruthy();
  });

  it('drops its error when a value comes from outside', async () => {
    render(<Harness />);
    const input = screen.getByRole<HTMLInputElement>('combobox');
    await userEvent.type(input, 'plcx');
    await userEvent.click(screen.getByRole('button', { name: 'Reset' }));
    expect(input.value).toBe('plc-2');
    expect(input.getAttribute('aria-invalid')).toBeNull();
  });

  it('asks for a choice once one was cleared, not when the field was only passed over', async () => {
    render(<Harness />);
    const input = screen.getByRole('combobox');
    await userEvent.click(input);
    await userEvent.tab();
    expect(input.getAttribute('aria-invalid')).toBeNull();
    await userEvent.type(input, 'plc-1');
    await userEvent.tab();
    await userEvent.clear(input);
    await userEvent.tab();
    expect(screen.getByTestId('v').textContent).toBe('null');
    expect(screen.getByText('Choose a node.')).toBeTruthy();
  });

  it('lets Esc through when there is nothing to close or clear', async () => {
    const onKeyDown = vi.fn();
    render(
      <div onKeyDown={onKeyDown}>
        <Harness />
      </div>,
    );
    await userEvent.type(screen.getByRole('combobox'), '{Escape}');
    expect(onKeyDown).toHaveBeenCalledOnce();
  });
});
