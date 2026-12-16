import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { RadioGroup, type RadioOption } from './RadioGroup';

const OPTIONS: readonly RadioOption[] = [
  { value: 'container', label: 'Containers', description: 'Fast to start; shares the host kernel.' },
  { value: 'vm', label: 'Virtual machines', description: 'Full isolation; slower to start.' },
  { value: 'hardware', label: 'Lab hardware', description: 'Real devices on a bridged port.' },
];

const meta = {
  title: 'Forms/Radio',
  component: RadioGroup,
  args: { legend: 'Run nodes as', options: OPTIONS, value: 'container', onChange: () => undefined },
  render: function Render(args) {
    const [value, setValue] = useState(args.value);
    return <RadioGroup {...args} value={value} onChange={setValue} />;
  },
} satisfies Meta<typeof RadioGroup>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Stacked: Story = {};
export const Inline: Story = { args: { inline: true } };
export const NoChoiceYet: Story = { args: { value: '' } };
export const WithHint: Story = { args: { hint: 'You can change it for each node later.' } };
export const Error: Story = { args: { value: '', error: 'Choose how the nodes run.' } };
export const UnavailableOption: Story = {
  args: {
    options: OPTIONS.map((o) => (o.value === 'vm' ? { ...o, disabledReason: 'Needs a host with KVM.' } : o)),
  },
};
