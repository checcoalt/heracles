import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { CpuIcon, DeployIcon, ExperimentIcon, MonitorIcon, SearchIcon, ServerIcon } from '../../icons';
import { TextField } from '../TextField';
import { SectionNav, type SectionNavItem } from './SectionNav';

const ITEMS: readonly SectionNavItem[] = [
  { id: 'interface', label: 'Interface', icon: MonitorIcon },
  { id: 'experiments', label: 'Experiments', icon: ExperimentIcon },
  { id: 'deployment', label: 'Deployment', icon: DeployIcon, count: 2 },
  { id: 'hardware', label: 'Hardware in the loop', icon: CpuIcon },
  { id: 'server', label: 'Server', icon: ServerIcon },
];

const meta = {
  title: 'Navigation/SectionNav',
  component: SectionNav,
  args: {
    label: 'Settings sections',
    items: ITEMS,
    current: 'deployment',
    countLabel: (n: number) => `${String(n)} unsaved`,
  },
  decorators: [
    (Story) => (
      <MemoryRouter>
        <div style={{ width: 'var(--size-sidebar)' }}>
          <Story />
        </div>
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof SectionNav>;

export default meta;
type Story = StoryObj<typeof meta>;

/** One section replaces the content; the current one is marked and counts its unsaved changes. */
export const Default: Story = {};

/** Live: picking a section moves the mark. */
export const Interactive: Story = {
  render: function Render(args) {
    const [current, setCurrent] = useState('experiments');
    return <SectionNav {...args} current={current} onSelect={setCurrent} />;
  },
};

/** With a search field above the list, as on the Settings page. */
export const WithHeader: Story = {
  args: {
    header: (
      <TextField
        label="Search settings"
        type="search"
        prefix={<SearchIcon className="hs-icon" aria-hidden />}
        placeholder="Name, key or value"
      />
    ),
  },
};

/** No current section, for example while search results replace the sections. */
export const NoneCurrent: Story = { args: { current: undefined } };

/** Headings group the items; each can be a link to a page. */
export const GroupedLinks: Story = {
  args: {
    label: 'Contents',
    current: 'install',
    items: [
      { id: 'intro', label: 'What Heracles is', href: '/docs/intro', group: 'Getting started' },
      { id: 'install', label: 'Installing on Linux', href: '/docs/install', group: 'Getting started' },
      { id: 'canvas', label: 'The topology canvas', href: '/docs/canvas', group: 'Building a scenario' },
      {
        id: 'nodes',
        label: 'Configuring a node whose name is too long for the pane',
        href: '/docs/nodes',
        group: 'Building a scenario',
      },
    ],
  },
};
