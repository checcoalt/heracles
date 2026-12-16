import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { EntryTable, type EntryTableProps, type EntryTableRow } from './EntryTable';

/** The table with its rows kept in state. */
function Stateful(
  props: Omit<EntryTableProps, 'rows' | 'onChange'> & { initial?: readonly EntryTableRow[] },
) {
  const { initial = [], ...rest } = props;
  const [rows, setRows] = useState<readonly EntryTableRow[]>(initial);
  return <EntryTable {...rest} rows={rows} onChange={setRows} />;
}

const DNS = [
  { key: 'name', label: 'Name', placeholder: 'historian.plant', mono: true },
  { key: 'target', label: 'Target', placeholder: '10.0.1.10', mono: true },
] as const;

const meta = {
  title: 'Forms/EntryTable',
  component: Stateful,
  args: {
    label: 'DNS records',
    noun: 'record',
    hint: 'A host name, then the address it resolves to.',
    columns: DNS,
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '36rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Stateful>;

export default meta;
type Story = StoryObj<typeof meta>;

/** No rows yet: only Add. */
export const Empty: Story = { args: { optional: true } };
export const Filled: Story = {
  args: {
    initial: [
      { name: 'historian.plant', target: '10.0.1.10' },
      { name: 'hmi.plant', target: '10.0.1.20' },
    ],
  },
};
/** Each wrong cell is marked, and its message is listed under the table by row. */
export const CellErrors: Story = {
  args: {
    initial: [
      { name: 'historian.plant', target: '10.0.1.10' },
      { name: 'hmi plant', target: '10.0.1.300' },
    ],
    errors: [
      undefined,
      { name: 'Use letters, digits, dots and hyphens.', target: 'Use an IPv4 or IPv6 address.' },
    ],
  },
};
/** A problem of the whole table. */
export const TableError: Story = {
  args: { error: 'Add at least one record, or turn DNS off.' },
};
/** Three columns with set widths, as for routes. */
export const ThreeColumns: Story = {
  args: {
    label: 'Static routes',
    noun: 'route',
    hint: 'A destination network, the gateway, and the interface it leaves from.',
    columns: [
      { key: 'dest', label: 'Destination', placeholder: '10.0.2.0/24', mono: true, width: '40%' },
      { key: 'via', label: 'Gateway', placeholder: '10.0.1.1', mono: true },
      { key: 'dev', label: 'Interface', placeholder: 'eth0', mono: true, width: '20%' },
    ],
    initial: [{ dest: '10.0.2.0/24', via: '10.0.1.1', dev: 'eth0' }],
  },
};
export const ReadOnly: Story = {
  args: {
    initial: [{ name: 'historian.plant', target: '10.0.1.10' }],
    readOnlyReason: 'The scenario is running; stop it to edit the records.',
  },
};
/** Long values stay on one line and scroll inside their cell. */
export const LongValues: Story = {
  args: {
    initial: [
      {
        name: 'very-long-service-name.water-treatment.stage-one.plant.example',
        target: '2001:db8:85a3:0:0:8a2e:370:7334',
      },
    ],
  },
};
