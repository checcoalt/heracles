import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { joinPort, splitPort } from '../../format/entryParts';
import { PartsTable, type PartsTableProps } from './PartsTable';

/** The table with its stored strings kept in state and shown under it. */
function Stateful(props: Omit<PartsTableProps, 'values' | 'onChange'> & { initial?: readonly string[] }) {
  const { initial = [], ...rest } = props;
  const [values, setValues] = useState<readonly string[]>(initial);
  return (
    <>
      <PartsTable {...rest} values={values} onChange={setValues} />
      <p>
        Stored: <code>{values.join(', ') || 'nothing'}</code>
      </p>
    </>
  );
}

const meta = {
  title: 'Forms/PartsTable',
  component: Stateful,
  args: {
    label: 'Published ports',
    noun: 'port',
    hint: 'A host port, the container port, and tcp or udp.',
    columns: [
      { key: 'host', label: 'Host', placeholder: '8080', mono: true },
      { key: 'container', label: 'Container', placeholder: '80', mono: true },
      { key: 'protocol', label: 'Protocol', placeholder: 'tcp', mono: true },
    ],
    split: splitPort,
    join: joinPort,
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

/** Stored as "8080:80/tcp", edited in three columns. */
export const Ports: Story = { args: { initial: ['8080:80/tcp', '2222:22/tcp'] } };
/** An entry's message lands on the column it is about. */
export const EntryError: Story = {
  args: {
    initial: ['8080:80/tcp', '9000:9000/http'],
    errors: [undefined, 'Use tcp or udp.'],
    errorColumn: () => 'protocol',
  },
};
export const Empty: Story = { args: { optional: true } };
