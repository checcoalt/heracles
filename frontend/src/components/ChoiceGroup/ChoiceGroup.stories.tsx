import type { Meta, StoryObj } from '@storybook/react';
import { Checkbox } from '../Checkbox';
import { ChoiceGroup } from './ChoiceGroup';

const meta = {
  title: 'Forms/ChoiceGroup',
  component: ChoiceGroup,
  args: {
    legend: 'Nodes to restart',
    children: (
      <>
        <Checkbox label="plc-1" defaultChecked />
        <Checkbox label="plc-2" />
        <Checkbox label="historian" />
      </>
    ),
  },
  argTypes: { children: { control: false } },
} satisfies Meta<typeof ChoiceGroup>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};
export const WithHint: Story = { args: { hint: 'Restarting keeps the captures.' } };
export const Error: Story = { args: { error: 'Choose at least one node to restart.' } };
export const Inline: Story = {
  args: {
    legend: 'Protocols to log',
    inline: true,
    children: (
      <>
        <Checkbox label="Modbus/TCP" defaultChecked />
        <Checkbox label="EtherNet/IP" />
        <Checkbox label="DNP3" />
      </>
    ),
  },
};
