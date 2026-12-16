import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import type { ComboOption } from '../Combobox';
import { MultiCombobox } from './MultiCombobox';

const OPTIONS: ComboOption[] = [
  { id: 'openplc', label: 'OpenPLC' },
  { id: 'freeradius', label: 'FreeRADIUS' },
  { id: 'kali', label: 'Kali' },
];

/** The field with its state, exposing the chosen ids as text. */
function Live({ initial = [] }: { initial?: string[] }) {
  const [values, setValues] = useState<string[]>(initial);
  return (
    <>
      <MultiCombobox
        label="Contains"
        options={OPTIONS}
        values={values}
        onChange={setValues}
        noun="node type"
      />
      <span data-testid="ids">{values.join(',')}</span>
    </>
  );
}

describe('MultiCombobox', () => {
  it('adds with Enter and keeps the list open for the next choice', async () => {
    const user = userEvent.setup();
    render(<Live />);
    const box = screen.getByRole('combobox');
    await user.type(box, 'open');
    await user.keyboard('{ArrowDown}{Enter}');
    expect(screen.getByTestId('ids').textContent).toBe('openplc');
    expect(box.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByRole('status').textContent).toBe('OpenPLC added, 1 node type chosen.');
  });

  it('removes a choice with Enter on it again', async () => {
    const user = userEvent.setup();
    render(<Live initial={['kali']} />);
    await user.type(screen.getByRole('combobox'), 'kal');
    await user.keyboard('{ArrowDown}{Enter}');
    expect(screen.getByTestId('ids').textContent).toBe('');
  });

  it('removes the last choice with Backspace in the empty field', async () => {
    const user = userEvent.setup();
    render(<Live initial={['openplc', 'kali']} />);
    await user.click(screen.getByRole('combobox'));
    await user.keyboard('{Backspace}');
    expect(screen.getByTestId('ids').textContent).toBe('openplc');
  });

  it('removes a chip and returns focus to the field', async () => {
    const user = userEvent.setup();
    render(<Live initial={['openplc', 'kali']} />);
    await user.click(screen.getByRole('button', { name: 'Remove OpenPLC' }));
    expect(screen.getByTestId('ids').textContent).toBe('kali');
    expect(document.activeElement).toBe(screen.getByRole('combobox'));
  });

  it('uses the given plural where adding s is wrong', () => {
    render(
      <MultiCombobox
        label="Added capabilities"
        options={[
          { id: 'NET_RAW', label: 'NET_RAW' },
          { id: 'CHOWN', label: 'CHOWN' },
        ]}
        values={['NET_RAW', 'CHOWN']}
        onChange={() => undefined}
        noun="capability"
        nounPlural="capabilities"
      />,
    );
    expect(screen.getByPlaceholderText('2 capabilities chosen')).toBeTruthy();
    expect(screen.getByRole('list', { name: 'Chosen capabilities' })).toBeTruthy();
  });
});
