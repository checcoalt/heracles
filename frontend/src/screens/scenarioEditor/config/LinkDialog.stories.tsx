import type { Meta, StoryObj } from '@storybook/react';
import { BusDialog } from './BusDialog';
import { LinkDialog } from './LinkDialog';

const meta = {
  title: 'Screens/Scenario editor/Link and bus dialogs',
  component: LinkDialog,
  args: {
    link: {
      a: { node: 'plc-1', iface: 'eth1' },
      b: { node: 'sw-1', iface: 'eth2' },
      aToB: { delayMs: 20, jitterMs: 5, rateBitsPerSec: 10_000_000 },
    },
    onSave: () => undefined,
    onClose: () => undefined,
  },
} satisfies Meta<typeof LinkDialog>;
export default meta;
type Story = StoryObj<typeof meta>;

/** A wired link with one direction conditioned. */
export const Link: Story = {};

/** While deployed: every field read only, with the reason. */
export const LinkDeployed: Story = { args: { readOnly: true } };

const BUS = {
  name: 'can-a',
  bitrate: 500_000,
  x: 0,
  y: 0,
  width: 400,
};
const TAPS = [
  { node: 'plc-1', iface: 'can0' },
  { node: 'ecu-1', iface: 'can0' },
];

/** A CAN bus: name, bitrate and members. */
export const Bus: Story = {
  render: () => (
    <BusDialog
      bus={BUS}
      taps={TAPS}
      nameError={() => undefined}
      onSave={() => undefined}
      onOpenNode={() => undefined}
      onClose={() => undefined}
    />
  ),
};
