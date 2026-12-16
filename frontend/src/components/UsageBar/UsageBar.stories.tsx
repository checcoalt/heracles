import type { Meta, StoryObj } from '@storybook/react';
import { formatBytes } from '../../format/bytes';
import { UsageBar, type UsageSegment } from './UsageBar';

const GIB = 1024 ** 3;
const MIB = 1024 ** 2;

const DOCKER: readonly UsageSegment[] = [
  { id: 'images', label: 'Images', value: 18.6 * GIB, reclaimable: 9.2 * GIB },
  { id: 'cache', label: 'Build cache', value: 14.9 * GIB, reclaimable: 11.1 * GIB },
  { id: 'volumes', label: 'Volumes', value: 3.5 * GIB, reclaimable: 96 * MIB },
  { id: 'containers', label: 'Containers', value: 1.4 * GIB, reclaimable: 1.3 * GIB },
  { id: 'networks', label: 'Networks', value: null, detail: '11, no disk size' },
];

const meta = {
  title: 'Data/UsageBar',
  component: UsageBar,
  args: { label: 'Space used by Docker', segments: DOCKER, format: formatBytes },
} satisfies Meta<typeof UsageBar>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The Docker host: four sized parts with a reclaimable share, and networks with no size. */
export const Default: Story = {};

/** Legend entries are buttons, here opening the part's tab. */
export const Selectable: Story = { args: { onSelect: () => undefined } };

/** Without reclaimable shares the key leaves and the total stands alone. */
export const UsedOnly: Story = {
  args: {
    label: 'Disk space by VM image',
    segments: [
      { id: 'win', label: 'Windows 10 engineering', value: 21 * GIB },
      { id: 'kali', label: 'Kali 2026.3', value: 9.4 * GIB },
      { id: 'deb', label: 'Debian 13 cloud', value: 610 * MIB },
    ],
  },
};

/** Loading: the part names stay, the amounts are placeholders. */
export const Loading: Story = { args: { loading: true } };

/** Nothing stored: the track stays empty and the total reads 0 B. */
export const Empty: Story = {
  args: { segments: DOCKER.map((s) => ({ ...s, value: s.value === null ? null : 0, reclaimable: 0 })) },
};

/** A narrow container puts each bar under its name and amount. */
export const Narrow: Story = {
  decorators: [
    (S) => (
      <div style={{ width: '20rem' }}>
        <S />
      </div>
    ),
  ],
};
