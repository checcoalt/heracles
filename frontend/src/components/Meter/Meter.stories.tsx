import type { Meta, StoryObj } from '@storybook/react';
import { CpuIcon } from '../../icons';
import { Meter } from './Meter';

const meta = {
  title: 'Data/Meter',
  component: Meter,
  args: {
    label: 'Memory',
    value: 11.2,
    max: 31.3,
    valueText: '11.2 GiB',
    detail: 'used of 31.3 GiB (36%)',
  },
  decorators: [
    (S) => (
      <div style={{ maxWidth: '22rem' }}>
        <S />
      </div>
    ),
  ],
} satisfies Meta<typeof Meter>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = { args: { warnAt: 28.2 } };

/** Over the threshold: the bar and a word in warning-fg, so the warning never rests on color. */
export const Warning: Story = {
  args: {
    label: 'Disk, scenarios folder',
    value: 929.2,
    max: 937,
    valueText: '7.8 GiB free',
    detail: 'of 937 GiB; warns under 10 GiB',
    warnAt: 927,
    warningLabel: 'Low space',
  },
};

/** The last figures known: faded, with the reason in the note. */
export const Stale: Story = {
  args: { warnAt: 28.2, stale: true, note: 'Not updated since 10:42:03, retrying' },
};

/** The amount is not known: an empty track and the reason in the detail. */
export const Unknown: Story = {
  args: { value: null, valueText: 'Not measured', detail: 'the backend gave no figure' },
};

/** The first figure has not come yet. */
export const Loading: Story = { args: { loading: true } };

/** Content under the bar, such as a per-core breakdown, comes from the consumer. */
export const WithBreakdown: Story = {
  args: {
    label: 'CPU',
    icon: CpuIcon,
    value: 23,
    max: 100,
    valueText: '23%',
    detail: 'of 16 cores',
    warnAt: 90,
    children: <p style={{ margin: 0 }}>Busiest: core 4, 61%</p>,
  },
};

/** A long label and detail wrap inside the card. */
export const LongContent: Story = {
  args: {
    label: 'Disk holding the scenarios folder and the VM images folder',
    detail: 'used of 31.3 GiB (36%), sampled over the last second on every core of this host',
    warnAt: 28.2,
  },
};

/** No detail and no threshold: the figure and the bar only. */
export const MissingContent: Story = { args: { detail: undefined } };

/** Compact meters stacked in a 16rem overlay, as on the editor canvas: one normal, one warning, one stale, one loading. */
export const CompactStack: Story = {
  render: () => (
    <div style={{ width: '16rem', display: 'grid', gap: 'var(--space-3)' }}>
      <Meter variant="compact" icon={CpuIcon} label="CPU" value={31} max={100} valueText="31%" warnAt={90} />
      <Meter
        variant="compact"
        label="Memory"
        value={29.1}
        max={31.3}
        valueText="29.1 GiB"
        detail="of 31.3"
        warnAt={28.2}
      />
      <Meter
        variant="compact"
        label="Disk"
        value={812}
        max={937}
        valueText="125 GiB free"
        stale
        note="Not updated since 10:42:03"
      />
      <Meter variant="compact" label="Swap" value={null} max={8} valueText="" loading />
    </div>
  ),
};
