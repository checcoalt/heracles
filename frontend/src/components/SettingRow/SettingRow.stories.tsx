import type { Meta, StoryObj } from '@storybook/react';
import { ClockIcon, MonitorIcon, UndoIcon, WarningIcon } from '../../icons';
import { Button } from '../Button';
import { SegmentedControl } from '../SegmentedControl';
import { Select } from '../Select';
import { Switch } from '../Switch';
import { Tag } from '../Tag';
import { TextField } from '../TextField';
import { ThemePreview, TileChoice } from '../TileChoice';
import { SettingRow } from './SettingRow';

const meta = {
  title: 'Forms/SettingRow',
  component: SettingRow,
  args: {
    label: 'Stop timeout',
    description: 'How long a node may take to stop before it is killed.',
    settingKey: 'deployment.stop_timeout',
    control: <TextField label="Stop timeout" defaultValue="5s" mono />,
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: 'var(--size-measure)' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof SettingRow>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

/** Changed and not saved: an accent edge, the saved value and Reset under the control. */
export const Draft: Story = {
  args: {
    draft: true,
    control: <TextField label="Stop timeout" defaultValue="10s" mono />,
    tags: <Tag label="Unsaved" />,
    footnote: (
      <>
        <span>Saved: 5s</span>
        <Button label="Reset to saved" variant="ghost" size="sm" icon={UndoIcon} />
      </>
    ),
  },
};

/** Saved but not yet in use: the backend reads it at the next restart. */
export const AfterRestart: Story = {
  args: {
    label: 'Readiness timeout',
    settingKey: 'deployment.readiness_timeout',
    control: <TextField label="Readiness timeout" defaultValue="180s" mono />,
    tags: <Tag label="After restart" tone="warning" icon={ClockIcon} />,
    footnote: <span>Running now: 120s</span>,
  },
};

export const Invalid: Story = {
  args: {
    draft: true,
    control: (
      <TextField
        label="Stop timeout"
        defaultValue="5 seconds"
        mono
        error="Enter a duration such as 500ms, 5s or 2m."
      />
    ),
    tags: <Tag label="Unsaved" />,
  },
};

export const WithSwitch: Story = {
  args: {
    label: 'Always pull base images',
    description: 'Off: images already on the host are reused.',
    settingKey: 'deployment.pull_always',
    control: <Switch label="Always pull base images" defaultChecked={false} onToggle={() => undefined} />,
  },
};

export const WithSelect: Story = {
  args: {
    label: 'Log level',
    description: undefined,
    settingKey: 'logging.level',
    control: (
      <Select
        label="Log level"
        defaultValue="info"
        options={['trace', 'debug', 'info', 'warn', 'error'].map((v) => ({ value: v, label: v }))}
      />
    ),
  },
};

/** A browser preference has no key: a tag says where it lives. */
export const BrowserPreference: Story = {
  args: {
    label: 'Theme',
    description: 'System follows the light, dark and contrast settings of your operating system.',
    settingKey: undefined,
    tags: <Tag label="This browser" tone="muted" icon={MonitorIcon} />,
    control: (
      <SegmentedControl
        label="Theme"
        value="system"
        onChange={() => undefined}
        segments={[
          { value: 'system', label: 'System' },
          { value: 'dark', label: 'Dark' },
          { value: 'light', label: 'Light' },
          { value: 'high-contrast', label: 'High contrast' },
        ]}
      />
    ),
  },
};

/** Long words and a directory that does not exist on the host. */
export const LongContent: Story = {
  args: {
    label: 'Directory holding the read-only catalog of the built-in node types offered to every scenario',
    description:
      "A path on the host where the backend runs, read at startup. A scenario's own src/nodes/ takes precedence over an entry of the same id here.",
    settingKey: 'paths.node_types_dir',
    tags: <Tag label="Not found on the host" tone="warning" icon={WarningIcon} />,
    control: (
      <TextField
        label="Node types dir"
        defaultValue="/srv/heracles/lab-installation/catalog/built-in-node-types"
        mono
      />
    ),
  },
};

/** In a narrow container the control moves under the words. */
export const Narrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ width: '22rem' }}>
        <Story />
      </div>
    ),
  ],
};

/** A wide control under the words: the theme tiles. */
export const Stacked: Story = {
  args: {
    label: 'Theme',
    description: 'System follows the light, dark and contrast settings of your operating system.',
    settingKey: undefined,
    stacked: true,
    tags: <Tag label="This browser" tone="muted" icon={MonitorIcon} />,
    control: (
      <TileChoice
        label="Theme"
        value="dark"
        onChange={() => undefined}
        tiles={[
          { value: 'system', label: 'System', preview: <ThemePreview theme="system" /> },
          { value: 'dark', label: 'Dark', preview: <ThemePreview theme="dark" /> },
          { value: 'light', label: 'Light', preview: <ThemePreview theme="light" /> },
          { value: 'high-contrast', label: 'High contrast', preview: <ThemePreview theme="high-contrast" /> },
        ]}
      />
    ),
  },
};
