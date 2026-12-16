import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { FailIcon, PlusIcon, SearchIcon, TrashIcon } from '../../icons';
import { Button } from '../Button';
import { EmptyState } from '../EmptyState';
import { StatusBadge, type Status } from '../StatusBadge';
import { Table, type Column, type TableProps } from './Table';

interface Row {
  id: string;
  name: string;
  status: Status;
  nodes: number;
  updated: string;
}

const ROWS: readonly Row[] = [
  { id: 'dam', name: 'dam-testbed', status: 'running', nodes: 36, updated: '2026-12-13 17:40' },
  { id: 'swat', name: 'swat-stage1', status: 'degraded', nodes: 12, updated: '2026-12-12 09:15' },
  { id: 'water', name: 'water-treatment', status: 'stopped', nodes: 18, updated: '2026-12-10 14:02' },
];

const COLUMNS: readonly Column<Row>[] = [
  { id: 'name', header: 'Name', cell: (r) => <code>{r.name}</code>, sortValue: (r) => r.name },
  {
    id: 'status',
    header: 'Status',
    cell: (r) => <StatusBadge status={r.status} plain />,
    sortValue: (r) => r.status,
  },
  {
    id: 'nodes',
    header: 'Nodes',
    numeric: true,
    priority: 'medium',
    cell: (r) => r.nodes,
    sortValue: (r) => r.nodes,
  },
  { id: 'updated', header: 'Updated', priority: 'low', cell: (r) => r.updated, sortValue: (r) => r.updated },
];

/** The table with its selection kept in state. */
function Stateful(props: Partial<TableProps<Row>> & { initial?: readonly string[] }) {
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set(props.initial));
  return (
    <Table
      caption="Scenarios"
      columns={COLUMNS}
      rows={ROWS}
      rowId={(r) => r.id}
      rowName={(r) => r.name}
      defaultSort={{ column: 'updated', direction: 'descending' }}
      countLabel={(n) => `${String(n)} scenarios`}
      actions={<Button label="New scenario" variant="primary" size="sm" icon={PlusIcon} />}
      selected={selected}
      onSelectedChange={setSelected}
      bulkActions={(ids) => (
        <Button label={`Delete ${String(ids.size)}`} variant="danger" size="sm" icon={TrashIcon} />
      )}
      rowActions={(r) => [
        { kind: 'item', label: `Delete ${r.name}`, icon: TrashIcon, danger: true, onSelect: () => undefined },
      ]}
      {...props}
    />
  );
}

const meta = {
  title: 'Data/Table',
  component: Stateful,
} satisfies Meta<typeof Stateful>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};
export const Selected: Story = { args: { initial: ['dam', 'water'] } };
/** Low priority columns leave first, then medium. */
export const Narrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ width: '26rem' }}>
        <Story />
      </div>
    ),
  ],
};
export const NoResults: Story = {
  args: {
    rows: [],
    empty: (
      <EmptyState
        icon={SearchIcon}
        compact
        title="No scenarios match waterx"
        actions={<Button label="Clear filter" size="sm" />}
      />
    ),
  },
};
export const Failed: Story = {
  args: {
    state: 'error',
    error: (
      <EmptyState
        icon={FailIcon}
        tone="danger"
        compact
        title="The scenarios did not load."
        actions={<Button label="Retry" size="sm" />}
      >
        The server did not answer within 10 seconds.
      </EmptyState>
    ),
  },
};
export const Loading: Story = { args: { state: 'loading' } };

/** A removal runs on one row: its menu gives way to a spinner and the word until it ends. */
export const RowBusy: Story = { args: { rowBusy: (r: Row) => (r.id === 'swat' ? 'Removing' : undefined) } };

/** No count in the bar, as under a FilterBar that already counts; the actions stay. */
export const WithoutCount: Story = { args: { countLabel: undefined } };
