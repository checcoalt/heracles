import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { DeployIcon, DownloadIcon, DuplicateIcon, TrashIcon, UploadIcon } from '../../icons';
import { Menu, type MenuEntry } from './Menu';

const noop = () => undefined;
const ENTRIES: readonly MenuEntry[] = [
  { kind: 'item', label: 'Deploy', icon: DeployIcon, shortcut: 'Ctrl+D', onSelect: noop },
  {
    kind: 'item',
    label: 'Duplicate',
    icon: DuplicateIcon,
    description: 'Topology and settings; no captures.',
    onSelect: noop,
  },
  { kind: 'item', label: 'Export', icon: DownloadIcon, onSelect: noop },
  {
    kind: 'item',
    label: 'Import nodes',
    icon: UploadIcon,
    disabledReason: 'Stop the scenario first.',
    onSelect: noop,
  },
  { kind: 'separator' },
  { kind: 'group', label: 'View' },
  { kind: 'check', label: 'Show the minimap', checked: true, onChange: noop },
  { kind: 'check', label: 'Show link labels', checked: false, onChange: noop },
  { kind: 'separator' },
  { kind: 'item', label: 'Delete scenario', icon: TrashIcon, danger: true, onSelect: noop },
];

const meta = {
  title: 'Overlays/Menu',
  component: Menu,
  args: { label: 'Scenario', entries: ENTRIES },
  argTypes: { entries: { control: false }, icon: { control: false } },
  parameters: { layout: 'centered' },
} satisfies Meta<typeof Menu>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Closed: Story = {};
/** Opened from the keyboard: focus is on the first item. */
export const Open: Story = {
  // Room below the trigger, so the open layer shows whole.
  parameters: { layout: 'padded' },
  decorators: [
    (Story) => (
      <div style={{ minHeight: '28rem' }}>
        <Story />
      </div>
    ),
  ],
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'Scenario' }));
  },
};
/** The row actions of a table or card: icon only, named for screen readers. */
export const IconOnly: Story = { args: { label: 'Actions for plc-1', iconOnly: true, variant: 'ghost' } };
