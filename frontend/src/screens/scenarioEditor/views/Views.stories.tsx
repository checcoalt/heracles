import type { Meta, StoryObj } from '@storybook/react';
import { HostResources } from './HostResources';
import { LinkLegend } from './LinkLegend';
import { Minimap } from './Minimap';

const GiB = 1024 ** 3;
const SAMPLE = {
  cpu: 23,
  memoryUsed: 11.2 * GiB,
  memoryTotal: 31.3 * GiB,
  diskFree: 182 * GiB,
  diskTotal: 476 * GiB,
  diskMin: 10 * GiB,
  at: new Date('2026-12-14T10:42:03'),
};

const meta = {
  title: 'Screens/Scenario editor/Views',
  parameters: { layout: 'padded' },
  decorators: [
    (Story) => (
      <div style={{ position: 'relative', width: '22rem', height: '22rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta;

export default meta;
type Story = StoryObj<typeof meta>;

const noop = () => undefined;

/** CPU, memory and disk, sampled every 2 s. */
export const Resources: Story = { render: () => <HostResources sample={SAMPLE} onClose={noop} /> };

/** Past 90 percent of CPU, and under the free disk deploys need: both meters warn in words too. */
export const ResourcesWarning: Story = {
  render: () => <HostResources sample={{ ...SAMPLE, cpu: 96, diskFree: 6 * GiB }} onClose={noop} />,
};

/** The last reading failed: the previous values stay, dimmed, with their time. */
export const ResourcesStale: Story = { render: () => <HostResources sample={SAMPLE} stale onClose={noop} /> };

/** Before the first reading. */
export const ResourcesLoading: Story = { render: () => <HostResources onClose={noop} /> };

/** The whole canvas in small: areas as tints, nodes in their category color, the view as an accent box. */
export const Map: Story = {
  render: () => (
    <Minimap
      world={{ x: 0, y: 0, width: 1600, height: 1000 }}
      view={{ x: 0, y: 0, width: 880, height: 620 }}
      areas={[
        { x: 0, y: 220, width: 560, height: 140, color: 'blue' },
        { x: 560, y: 220, width: 300, height: 380, color: 'violet' },
        { x: 1000, y: 500, width: 560, height: 440, color: 'red' },
      ]}
      nodes={[
        { x: 300, y: 60, width: 240, height: 80, category: 'network' },
        { x: 20, y: 260, width: 240, height: 80, category: 'control' },
        { x: 300, y: 260, width: 240, height: 80, category: 'engineering' },
        { x: 580, y: 260, width: 240, height: 80, category: 'network' },
        { x: 1040, y: 560, width: 240, height: 80, category: 'attack' },
        { x: 1300, y: 820, width: 240, height: 80, category: 'attack' },
      ]}
      onJump={noop}
      onPan={noop}
      onZoom={noop}
      onClose={noop}
    />
  ),
};

/** The media on the canvas, signal wires, and the pin states. */
export const Legend: Story = {
  render: () => <LinkLegend media={['ethernet', 'wifi', 'can']} signals onClose={noop} />,
};

/** A canvas with no links yet. */
export const LegendEmpty: Story = { render: () => <LinkLegend media={[]} onClose={noop} /> };
