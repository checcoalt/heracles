import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { EntryList, type EntryListProps } from './EntryList';

/** The list with its entries kept in state. */
function Stateful(props: Omit<EntryListProps, 'values' | 'onChange'> & { initial?: readonly string[] }) {
  const { initial = [], ...rest } = props;
  const [values, setValues] = useState<readonly string[]>(initial);
  return <EntryList {...rest} values={values} onChange={setValues} />;
}

const meta = {
  title: 'Forms/EntryList',
  component: Stateful,
  args: {
    label: 'Published ports',
    noun: 'port',
    hint: 'Host port, container port, then tcp or udp: 2222:22/tcp',
    placeholder: '8080:80/tcp',
    mono: true,
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '32rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Stateful>;

export default meta;
type Story = StoryObj<typeof meta>;

/** No entries yet: only Add. */
export const Empty: Story = { args: { optional: true } };
export const Filled: Story = { args: { initial: ['2222:22/tcp', '8080:80/tcp'] } };
/** Each entry says what is wrong with it, under it. */
export const EntryError: Story = {
  args: {
    initial: ['2222:22/tcp', '80:8080/http'],
    errors: [undefined, 'Use tcp or udp after the slash, as in 8080:80/tcp.'],
  },
};
/** A problem of the whole list. */
export const ListError: Story = {
  args: {
    label: 'Allowed destinations',
    noun: 'destination',
    hint: 'A host, a colon, then a port: updates.example.org:443',
    placeholder: 'host:443',
    error: 'Add at least one host:port, or choose None.',
  },
};
export const ReadOnly: Story = {
  args: {
    label: 'Environment',
    noun: 'variable',
    hint: 'Variables the container starts with.',
    initial: ['TZ=UTC', 'LOG_LEVEL=debug'],
    readOnlyReason: 'The Dockerfile sets the environment; edit it in the Image tab.',
  },
};
/** Long entries stay on one line and scroll inside their box. */
export const LongEntries: Story = {
  args: {
    label: 'Mounts',
    noun: 'mount',
    hint: 'Host path, then an absolute container path, then ro or rw',
    initial: ['/srv/heracles/shared/datasets/water-treatment/2026-12/raw:/data/raw:ro'],
  },
};
