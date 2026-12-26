import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { Breadcrumb } from './Breadcrumb';

const meta = {
  title: 'Navigation/Breadcrumb',
  component: Breadcrumb,
  decorators: [
    (Story) => (
      <MemoryRouter>
        <Story />
      </MemoryRouter>
    ),
  ],
  args: {
    trail: [
      { label: 'Scenarios', href: '/scenarios' },
      { label: 'dam-testbed', href: '/dam' },
      { label: 'Control zone', href: '/zone' },
    ],
    current: 'plc-1',
  },
} satisfies Meta<typeof Breadcrumb>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};
const LONG = 'Modbus register map of the spillway gate controller';
export const LongName: Story = { args: { current: LONG } };
/** The levels from the second one on move into More; the first and the current page stay. */
export const Narrow: Story = {
  args: { current: LONG },
  decorators: [
    (Story) => (
      <div style={{ width: '20rem' }}>
        <Story />
      </div>
    ),
  ],
};
