import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { DownloadIcon } from '../../icons';
import { Button } from '../Button';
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
  { id: 'runtime', label: 'Runtime', disabledReason: 'Deploy the scenario to see its runtime.', panel: null },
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

/** Buttons for the whole set sit at the end of the bar and keep their room. */
export const WithActions: Story = {
  args: {
    actions: <Button label="Download all" icon={DownloadIcon} iconOnly variant="ghost" size="sm" />,
  },
};
