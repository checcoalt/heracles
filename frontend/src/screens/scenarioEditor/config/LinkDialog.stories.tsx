import type { Meta, StoryObj } from '@storybook/react';
import { BusDialog } from './BusDialog';
import { LinkDialog } from './LinkDialog';
import { LiveLinkDialog } from './LiveLinkDialog';
import { pretend } from '../../../api/pretend';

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

/** While the topology cannot change: every field read only, with the reason. */
export const LinkLocked: Story = { args: { locked: 'Stop the scenario to change the topology.' } };

/** A running link that has the scenario's values. */
export const RunningLink: Story = {
  render: ({ link }) => (
    <LiveLinkDialog
      link={{ deployed: link, current: link }}
      onApply={() => pretend(600)}
      onClose={() => undefined}
    />
  ),
};

/** A running link that was changed: each value in force has the scenario's under it. */
export const RunningLinkChanged: Story = {
  render: ({ link }) => (
    <LiveLinkDialog
      link={{ deployed: link, current: { ...link, aToB: { lossPercent: 100 } } }}
      onApply={() => pretend(600)}
      onClose={() => undefined}
    />
  ),
};

/** Apply now refused by the backend, whose reason stays with what was typed. */
export const RunningLinkRefused: Story = {
  render: ({ link }) => (
    <LiveLinkDialog
      link={{ deployed: link, current: { a: link.a, b: link.b } }}
      onApply={async () => {
        await pretend(600);
        throw new Error('The link is not wired: one of its nodes is not running.');
      }}
      onClose={() => undefined}
    />
  ),
};

const BUS = {
  id: 'can-a',
  name: 'can-a',
  bitrate: 500_000,
  x: 0,
  y: 0,
  width: 400,
  members: [
    { node: 'plc-1', iface: 'can0' },
    { node: 'ecu-1', iface: 'can0' },
  ],
};

/** A CAN bus: name, bitrate and members. */
export const Bus: Story = {
  render: () => (
    <BusDialog
      bus={BUS}
      candidates={() => [{ node: 'rtu-1', iface: 'can0', isNew: true }]}
      nameError={() => undefined}
      onSave={() => undefined}
      onOpenNode={() => undefined}
      onClose={() => undefined}
    />
  ),
};
