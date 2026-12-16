import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { RepositoryIcon } from '../../icons';
import { Chip } from './Chip';

const noop = () => undefined;

const meta = {
  title: 'Data/Chip',
  component: Chip,
  args: { label: 'OpenPLC' },
} satisfies Meta<typeof Chip>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Plain: Story = {};

export const Removable: Story = { args: { kind: 'Contains', onRemove: noop } };

export const WithIcon: Story = { args: { label: 'heracles-cps/swat-stage1', icon: RepositoryIcon } };

/** A long value wraps inside the chip instead of being cut. */
export const LongValue: Story = {
  render: () => (
    <div style={{ width: '14rem' }}>
      <Chip kind="Search" label="remote telemetry units over an 802.11s mesh" onRemove={noop} />
    </div>
  ),
};

/** A toggle for one option of a set, off. */
export const Toggle: Story = {
  args: {
    label: 'NET_RAW',
    mono: true,
    pressed: false,
    onToggle: noop,
    description: 'Raw sockets: ping, packet crafting, raw scans',
  },
};

/** Pressed: a tick and the accent, not color alone. */
export const TogglePressed: Story = { args: { ...Toggle.args, pressed: true } };

/** A set of toggles that wraps to its container, as in a capability list. */
export const ToggleSet: Story = {
  render: function ToggleSet() {
    const options = [
      'CHOWN',
      'NET_ADMIN',
      'NET_BIND_SERVICE',
      'NET_RAW',
      'SYS_ADMIN',
      'SYS_PTRACE',
      'SYS_TIME',
    ];
    const [on, setOn] = useState<readonly string[]>(['NET_RAW']);
    return (
      <div
        role="group"
        aria-label="Added capabilities"
        style={{ display: 'flex', flexWrap: 'wrap', gap: '8px', maxWidth: '24rem' }}
      >
        {options.map((o) => (
          <Chip
            key={o}
            label={o}
            mono
            pressed={on.includes(o)}
            onToggle={(p) => {
              setOn((v) => (p ? [...v, o] : v.filter((x) => x !== o)));
            }}
          />
        ))}
      </div>
    );
  },
};
