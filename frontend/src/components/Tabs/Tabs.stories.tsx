import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { Tab } from './Tab';
import { Tabs, type TabItem } from './Tabs';

const TABS: readonly TabItem[] = [
  { id: 'nodes', label: 'Nodes', count: 36, panel: <p>36 nodes in 4 zones.</p> },
  { id: 'links', label: 'Links', count: 41, panel: <p>41 links on 3 media.</p> },
  {
    id: 'problems',
    label: 'Problems',
    count: 2,
    countTone: 'danger',
    panel: <p>2 nodes use images that are not built.</p>,
  },
  { id: 'captures', label: 'Captures', panel: <p>No captures yet.</p> },
  { id: 'history', label: 'History', panel: <p>14 saved versions.</p> },
  { id: 'runtime', label: 'Runtime', panel: <p>Not deployed.</p> },
];

const meta = {
  title: 'Navigation/Tabs',
  component: Tabs,
  args: { label: 'Scenario views', tabs: TABS, selected: 'nodes', onSelect: () => undefined },
  argTypes: { tabs: { control: false } },
  render: function Render(args) {
    const [selected, setSelected] = useState(args.selected);
    return <Tabs {...args} selected={selected} onSelect={setSelected} />;
  },
} satisfies Meta<typeof Tabs>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};
export const ProblemsSelected: Story = { args: { selected: 'problems' } };
/** Tabs that do not fit move into More; the selected one stays in the row. */
export const Narrow: Story = {
  args: { selected: 'history' },
  decorators: [
    (Story) => (
      <div style={{ width: '20rem' }}>
        <Story />
      </div>
    ),
  ],
};

/** One tab alone, in the small size: a tool panel builds its own row with it. */
export const SmallTabs: Story = {
  render: () => (
    <div role="tablist" aria-label="Logs" style={{ display: 'flex', height: 'var(--size-control-lg)' }}>
      <Tab selected size="sm">
        Deploy
      </Tab>
      <Tab selected={false} size="sm">
        plc-1 logs
      </Tab>
    </div>
  ),
};
