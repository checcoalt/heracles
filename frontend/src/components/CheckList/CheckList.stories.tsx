import type { Meta, StoryObj } from '@storybook/react';
import { CheckList, type CheckItem } from './CheckList';

const ATTENTION: readonly CheckItem[] = [
  {
    id: 'net_admin',
    label: 'Host network privilege',
    status: 'failed',
    detail: 'Missing CAP_NET_ADMIN and CAP_NET_RAW: scenario links cannot be wired or captured.',
    impact: 'Blocks every deploy.',
    remedy: 'sudo setcap cap_net_admin,cap_net_raw,cap_sys_admin,cap_sys_ptrace+ep "$(command -v heracles)"',
  },
  {
    id: 'kvm',
    label: 'Virtualization (/dev/kvm)',
    status: 'warning',
    scope: 'KVM-accelerated vm nodes',
    detail: '/dev/kvm: no such file or directory, so a vm node starts only with accel: emulated',
    impact: 'Blocks only scenarios with KVM-accelerated vm nodes.',
    remedy: '# Enable VT-x or AMD-V in the BIOS, then:\nsudo modprobe kvm_intel',
  },
];

const PASSED: readonly CheckItem[] = [
  { id: 'docker', label: 'Docker daemon', status: 'passed', detail: 'Docker 28.3.1, daemon reachable' },
  { id: 'clock', label: 'Clock synchronization', status: 'passed', detail: 'System clock synchronized' },
  {
    id: 'can',
    label: 'CAN stack',
    status: 'passed',
    scope: 'can scenarios',
    detail: 'can, can_raw, vcan available',
  },
  {
    id: 'images',
    label: 'Node runtime images',
    status: 'info',
    detail: 'node-runner, network present; qemu-runner absent: built on next deploy',
  },
];

const meta = {
  title: 'Data/CheckList',
  component: CheckList,
  args: { items: ATTENTION },
} satisfies Meta<typeof CheckList>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Checks that need attention: what was found, what it blocks, and the commands that fix it. */
export const Detailed: Story = {};

/** Checks that passed, one row each. */
export const Compact: Story = { args: { items: PASSED, density: 'compact' } };

/** One check running again: its impact and remedy hide until it answers. */
export const Checking: Story = {
  args: { items: [{ ...ATTENTION[0], status: 'checking' } as CheckItem, ...ATTENTION.slice(1)] },
};

export const CompactChecking: Story = {
  args: { density: 'compact', items: PASSED.map((c, i) => (i === 1 ? { ...c, status: 'checking' } : c)) },
};

/** A narrow container: the remedy uses the full width; compact rows stack. */
export const Narrow: Story = {
  args: { items: [...ATTENTION] },
  decorators: [
    (S) => (
      <div style={{ maxWidth: '26rem' }}>
        <S />
      </div>
    ),
  ],
};

export const NarrowCompact: Story = { ...Narrow, args: { items: PASSED, density: 'compact' } };

/** Long labels, details and commands wrap or scroll inside the card; nothing leaves it. */
export const LongContent: Story = {
  args: {
    items: [
      {
        id: 'hardware',
        label: 'Host hardware inventory with a label long enough to wrap onto a second line',
        status: 'warning',
        scope: 'hardware nodes',
        detail:
          'Reserved to the host, cannot be attached: eth0 carries the default route, wlp0s20f3 holds the control plane address 192.168.122.1, and /dev/ttyUSB0 is not a character device.',
        impact: 'Blocks only scenarios with hardware nodes.',
        remedy:
          '# Remove the reserved ports from [hardware.ports] in config.toml, then restart heracles:\nsudo systemctl restart heracles && journalctl -u heracles --since "1 minute ago" --no-pager | grep -i hardware',
      },
    ],
  },
};

/** Only what is required: no scope, no impact, no remedy. */
export const MissingContent: Story = {
  args: {
    items: [
      {
        id: 'clock',
        label: 'Clock synchronization',
        status: 'warning',
        detail: 'Could not read the clock state.',
      },
    ],
  },
};
