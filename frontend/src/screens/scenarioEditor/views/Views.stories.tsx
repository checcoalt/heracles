import type { Meta, StoryObj } from '@storybook/react';
import { HostResources } from './HostResources';
import { LinkLegend } from './LinkLegend';
import { Minimap } from './Minimap';

const GiB = 1024 ** 3;
/** A host at that CPU and memory use, always the same. */
const host = (cpuPercent: number, memUsed: number) => () =>
  Promise.resolve({
    cpuPercent,
    // Shares around the host's own, the fourth core the busiest.
    cores: Array.from({ length: 16 }, (_, index) => ({
      index,
      percent: Math.min(
        99,
        Math.round(cpuPercent * (0.6 + ((index * 7) % 10) / 12) + (index === 3 ? 30 : 0)),
      ),
    })),
    memUsedBytes: memUsed * GiB,
    memTotalBytes: 32 * GiB,
  });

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

/** CPU, with a bar per core, and memory, sampled while the card is open. */
export const Resources: Story = { render: () => <HostResources sampleHost={host(23, 11)} onClose={noop} /> };

/** Past 90 percent: the meters warn in words too. */
export const ResourcesWarning: Story = {
  render: () => <HostResources sampleHost={host(96, 30)} onClose={noop} />,
};

/** Before the first reading. */
export const ResourcesLoading: Story = {
  render: () => <HostResources sampleHost={() => new Promise(noop)} onClose={noop} />,
};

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
  render: () => (
    <LinkLegend
      media={['ethernet', 'wifi', 'can']}
      signals
      marks={['conditioned', 'altered']}
      onClose={noop}
    />
  ),
};

/** A canvas with no links yet. */
export const LegendEmpty: Story = { render: () => <LinkLegend media={[]} onClose={noop} /> };
