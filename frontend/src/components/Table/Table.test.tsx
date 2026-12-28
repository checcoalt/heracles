import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { Table, type Column } from './Table';

interface Row {
  id: string;
  name: string;
  nodes: number;
}
const ROWS: Row[] = [
  { id: '1', name: 'charlie', nodes: 5 },
  { id: '2', name: 'alpha', nodes: 30 },
  { id: '3', name: 'bravo', nodes: 12 },
];
const COLUMNS: Column<Row>[] = [
  { id: 'name', header: 'Name', cell: (r) => r.name, sortValue: (r) => r.name },
  { id: 'nodes', header: 'Nodes', numeric: true, cell: (r) => r.nodes, sortValue: (r) => r.nodes },
];

function Harness({ rows = ROWS }: { rows?: Row[] }) {
  const [sel, setSel] = useState<ReadonlySet<string>>(new Set());
  return (
    <>
      <span data-testid="sel">{[...sel].sort().join(',')}</span>
      <Table
        caption="Scenarios"
        columns={COLUMNS}
        rows={rows}
        rowId={(r) => r.id}
        rowName={(r) => r.name}
        countLabel={(n) => `${String(n)} scenarios`}
        selected={sel}
        onSelectedChange={setSel}
        bulkActions={() => null}
      />
    </>
  );
}

const names = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((r) => within(r).getAllByRole('cell')[1]?.textContent);

describe('Table', () => {
  it('sorts by a column, then the other way', async () => {
    render(<Harness />);
    await userEvent.click(screen.getByRole('button', { name: 'Name' }));
    expect(names()).toEqual(['alpha', 'bravo', 'charlie']);
    expect(screen.getByRole('columnheader', { name: /Name/ }).getAttribute('aria-sort')).toBe('ascending');
    await userEvent.click(screen.getByRole('button', { name: 'Name' }));
    expect(names()).toEqual(['charlie', 'bravo', 'alpha']);
  });

  it('sorts names as people do, and rows without a value last in both directions', async () => {
    const names = ['plc-10', undefined, 'plc-2'];
    render(
      <Table
        caption="Containers"
        columns={[
          {
            id: 'node',
            header: 'Node',
            cell: (r: { name?: string }) => r.name ?? 'none',
            sortValue: (r) => r.name,
          },
        ]}
        rows={names.map((name) => ({ ...(name && { name }) }))}
        rowId={(r) => r.name ?? 'none'}
        rowName={(r) => r.name ?? 'none'}
      />,
    );
    const shown = () => screen.getAllByRole('cell').map((c) => c.textContent);
    await userEvent.click(screen.getByRole('button', { name: 'Node' }));
    expect(shown()).toEqual(['plc-2', 'plc-10', 'none']);
    await userEvent.click(screen.getByRole('button', { name: 'Node' }));
    expect(shown()).toEqual(['plc-10', 'plc-2', 'none']);
  });

  it('draws a hundred rows at a time, sorted over all of them, when none can be selected', async () => {
    const rows = Array.from({ length: 250 }, (_, i) => ({ id: String(i), name: `n${String(i)}`, nodes: i }));
    render(
      <Table caption="Calls" columns={COLUMNS} rows={rows} rowId={(r) => r.id} rowName={(r) => r.name} />,
    );
    expect(screen.queryByRole('cell', { name: 'n249' })).toBeNull();
    const nodes = screen.getByRole('button', { name: 'Nodes' });
    await userEvent.click(nodes);
    await userEvent.click(nodes);
    expect(screen.getByRole('cell', { name: 'n249' })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Show 100 more of 150' }));
    await userEvent.click(screen.getByRole('button', { name: 'Show 50 more of 50' }));
    expect(screen.getAllByRole('row')).toHaveLength(251);
    expect(screen.queryByRole('button', { name: /^Show/ })).toBeNull();
  });

  it('selects a range with Shift, and all from the header', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getByRole('checkbox', { name: 'Select charlie' }));
    await user.keyboard('{Shift>}');
    await user.click(screen.getByRole('checkbox', { name: 'Select bravo' }));
    await user.keyboard('{/Shift}');
    expect(screen.getByTestId('sel').textContent).toBe('1,2,3');
    expect(screen.getByRole('status').textContent).toBe('3 selected');
    await user.click(screen.getByRole('checkbox', { name: 'Select all scenarios' }));
    expect(screen.getByTestId('sel').textContent).toBe('');
  });

  it('drops rows that leave from the selection', async () => {
    const { rerender } = render(<Harness />);
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select alpha' }));
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select bravo' }));
    rerender(<Harness rows={ROWS.filter((r) => r.name !== 'alpha')} />);
    expect(screen.getByTestId('sel').textContent).toBe('3');
  });

  it("replaces a busy row's actions with its word", () => {
    render(
      <Table
        caption="Scenarios"
        columns={COLUMNS}
        rows={ROWS}
        rowId={(r) => r.id}
        rowName={(r) => r.name}
        rowActions={() => [{ kind: 'item', label: 'Delete', onSelect: () => undefined }]}
        rowBusy={(r) => (r.id === '2' ? 'Removing' : undefined)}
      />,
    );
    const busy = screen.getByRole('status');
    expect(busy.textContent).toBe('Removing alpha');
    expect(busy.closest('tr')?.getAttribute('aria-busy')).toBe('true');
    expect(screen.queryByRole('button', { name: 'Actions for alpha' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Actions for bravo' })).toBeTruthy();
  });

  it('leaves the bar out when there is neither a count nor actions', () => {
    const { container } = render(
      <Table caption="Scenarios" columns={COLUMNS} rows={ROWS} rowId={(r) => r.id} rowName={(r) => r.name} />,
    );
    expect(container.querySelector('.hs-bulkbar')).toBeNull();
  });
});
