import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { LogIcon, NetworkIcon, TrashIcon } from '../../icons';
import { SegmentedControl, type SegmentedControlProps } from './SegmentedControl';

/** The control with its value kept in state. */
function Stateful(props: Omit<SegmentedControlProps, 'onChange'>) {
  const [value, setValue] = useState(props.value);
  return <SegmentedControl {...props} value={value} onChange={setValue} />;
}

const WORDS = [
  { value: '15m', label: '15 minutes' },
  { value: '1h', label: '1 hour' },
  { value: '24h', label: '24 hours' },
  { value: 'all', label: 'Since deploy' },
];

const meta = {
  title: 'Forms/SegmentedControl',
  component: Stateful,
  args: { label: 'Time range', segments: WORDS, value: '1h' },
  argTypes: { segments: { control: false } },
} satisfies Meta<typeof Stateful>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Words: Story = {};
const ICONS = {
  label: 'View',
  value: 'topology',
  segments: [
    { value: 'topology', label: 'Topology', icon: NetworkIcon },
    { value: 'logs', label: 'Logs', icon: LogIcon },
    { value: 'trash', label: 'Deleted', icon: TrashIcon, disabled: true },
  ],
  hint: 'Deleted nodes appear once something is deleted.',
};
export const Icons: Story = { args: ICONS };
/** Under 22em the icon version keeps its icons; the words move into the tooltip. */
export const IconsNarrow: Story = {
  args: ICONS,
  decorators: [
    (Story) => (
      <div style={{ width: '14rem' }}>
        <Story />
      </div>
    ),
  ],
};
/** The word version wraps onto a second line rather than overflow. */
export const WordsNarrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ width: '16rem' }}>
        <Story />
      </div>
    ),
  ],
};
