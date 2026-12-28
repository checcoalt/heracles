import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { EntryTable, type EntryTableRow } from './EntryTable';

const COLUMNS = [
  { key: 'name', label: 'Name' },
  { key: 'target', label: 'Target' },
];

/** Keeps the rows in state, as a form would. */
function Harness({ initial = [] }: { initial?: EntryTableRow[] }) {
  const [rows, setRows] = useState<readonly EntryTableRow[]>(initial);
  return <EntryTable label="DNS records" noun="record" columns={COLUMNS} rows={rows} onChange={setRows} />;
}

describe('EntryTable', () => {
  it('names each cell by column and row, and adds a row focused on its first cell', async () => {
    const user = userEvent.setup();
    render(<Harness initial={[{ name: 'a.plant', target: '10.0.0.1' }]} />);
    expect(screen.getByLabelText<HTMLInputElement>('Target, row 1').value).toBe('10.0.0.1');
    await user.click(screen.getByRole('button', { name: 'Add record' }));
    await new Promise((r) => requestAnimationFrame(r));
    expect(document.activeElement).toBe(screen.getByLabelText('Name, row 2'));
    await user.type(screen.getByLabelText('Name, row 2'), 'b.plant');
    expect(screen.getByLabelText<HTMLInputElement>('Name, row 2').value).toBe('b.plant');
  });

  it('removes a row and moves focus to Add when none is left', async () => {
    const user = userEvent.setup();
    render(<Harness initial={[{ name: 'a.plant', target: '10.0.0.1' }]} />);
    await user.click(screen.getByRole('button', { name: 'Remove record 1' }));
    await new Promise((r) => requestAnimationFrame(r));
    expect(screen.queryByRole('table')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Add record' }));
  });

  it('keeps the lines of a value, and adds one with Enter, where a column takes several', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const columns = [{ key: 'value', label: 'Value', lines: true }];
    render(
      <EntryTable
        label="Environment"
        noun="variable"
        columns={columns}
        rows={[{ value: 'ann:1\nbob:2' }]}
        onChange={onChange}
      />,
    );
    const cell = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Value, row 1' });
    expect(cell.value).toBe('ann:1\nbob:2');
    await user.type(cell, '{Enter}');
    expect(onChange).toHaveBeenCalledWith([{ value: 'ann:1\nbob:2\n' }]);
  });

  it('scrolls its table with the keyboard, by the name of the list', () => {
    render(<Harness initial={[{ name: 'a', target: '1' }]} />);
    const areas = screen.getAllByRole('group', { name: 'DNS records' }).filter((g) => g.tabIndex === 0);
    expect(areas.map((g) => within(g).queryByRole('table') !== null)).toEqual([true]);
  });

  it('shows a problem of the whole list', () => {
    render(
      <EntryTable
        label="DNS records"
        noun="record"
        columns={COLUMNS}
        rows={[]}
        onChange={() => undefined}
        error="Add at least one record."
      />,
    );
    expect(screen.getByRole('alert').textContent).toBe('Add at least one record.');
  });

  it('marks wrong cells and lists their messages by row', () => {
    render(
      <EntryTable
        label="DNS records"
        noun="record"
        columns={COLUMNS}
        rows={[
          { name: 'a', target: '1' },
          { name: 'b c', target: '2' },
        ]}
        onChange={() => undefined}
        errors={[undefined, { name: 'Use letters, digits, dots and hyphens.' }]}
      />,
    );
    const cell = screen.getByLabelText('Name, row 2');
    expect(cell.getAttribute('aria-invalid')).toBe('true');
    const msg = document.getElementById(cell.getAttribute('aria-describedby') ?? '');
    expect(msg?.textContent).toBe('Row 2, Name: Use letters, digits, dots and hyphens.');
    expect(screen.getByLabelText('Name, row 1').getAttribute('aria-invalid')).toBeNull();
  });

  it('reports blur by row and column, and hides editing when read only', () => {
    const blurred: string[] = [];
    const { rerender } = render(
      <EntryTable
        label="DNS records"
        noun="record"
        columns={COLUMNS}
        rows={[{ name: 'a', target: '1' }]}
        onChange={() => undefined}
        onBlurCell={(row, key) => blurred.push(`${String(row)}:${key}`)}
      />,
    );
    fireEvent.blur(screen.getByLabelText('Target, row 1'));
    expect(blurred).toEqual(['0:target']);
    rerender(
      <EntryTable
        label="DNS records"
        noun="record"
        columns={COLUMNS}
        rows={[{ name: 'a', target: '1' }]}
        onChange={() => undefined}
        readOnlyReason="The scenario is running."
      />,
    );
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.getByLabelText('Name, row 1').hasAttribute('readonly')).toBe(true);
  });
});

describe('EntryTable select columns', () => {
  it('offers a closed set as a select, and starts a new row at its first option', async () => {
    const onChange = vi.fn();
    render(
      <EntryTable
        label="VLANs"
        noun="rule"
        columns={[
          {
            key: 'iface',
            label: 'Interface',
            options: [
              { value: 'eth0', label: 'eth0' },
              { value: 'eth1', label: 'eth1' },
            ],
          },
          { key: 'ids', label: 'VLAN IDs' },
        ]}
        rows={[{ iface: 'eth1', ids: '10' }]}
        onChange={onChange}
      />,
    );
    const select = screen.getByRole('combobox', { name: 'Interface, row 1' });
    expect((select as HTMLSelectElement).value).toBe('eth1');
    await userEvent.selectOptions(select, 'eth0');
    expect(onChange).toHaveBeenLastCalledWith([{ iface: 'eth0', ids: '10' }]);
    await userEvent.click(screen.getByRole('button', { name: 'Add rule' }));
    expect(onChange).toHaveBeenLastCalledWith([
      { iface: 'eth1', ids: '10' },
      { iface: 'eth0', ids: '' },
    ]);
  });

  it('takes the choices of a cell from its row, as text without any, and sets what depends on it', async () => {
    const onChange = vi.fn();
    const letters = (...values: string[]) => values.map((value) => ({ value, label: value }));
    const columns = [
      { key: 'kind', label: 'Kind', options: letters('a', 'b'), sets: () => ({ value: '' }) },
      {
        key: 'value',
        label: 'Value',
        options: (r: EntryTableRow) => (r.kind === 'b' ? undefined : letters('x')),
      },
      { key: 'note', label: 'Note', placeholder: (r: EntryTableRow) => `About ${r.kind ?? ''}` },
    ];
    render(
      <EntryTable
        label="Things"
        noun="thing"
        columns={columns}
        rows={[
          { kind: 'a', value: 'x', note: 'kept' },
          { kind: 'b', value: 'free', note: '' },
        ]}
        onChange={onChange}
      />,
    );
    expect(screen.getByRole('combobox', { name: 'Value, row 1' })).toBeTruthy();
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Value, row 2' }).value).toBe('free');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Note, row 2' }).placeholder).toBe(
      'About b',
    );
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Kind, row 1' }), 'b');
    expect(onChange.mock.lastCall?.[0]).toMatchObject([{ kind: 'b', value: '', note: 'kept' }, {}]);
    await userEvent.click(screen.getByRole('button', { name: 'Add thing' }));
    expect(onChange.mock.lastCall?.[0]).toMatchObject([{}, {}, { kind: 'a', value: 'x', note: '' }]);
  });
});
