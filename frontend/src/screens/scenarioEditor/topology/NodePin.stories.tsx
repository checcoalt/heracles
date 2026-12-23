import type { Meta, StoryObj } from '@storybook/react';
import { interfaceFacts, signalFacts } from './interfaceFacts';
import { NodePin, type NodePinProps } from './NodePin';
import type { NodeInterface } from './types';

/** A pin from an interface, as the node draws it. */
function pinFor(iface: NodeInterface, extra: Partial<NodePinProps> = {}, linkedTo?: string): NodePinProps {
  return {
    medium: iface.medium,
    ...(iface.role ? { role: iface.role } : {}),
    linked: linkedTo !== undefined || iface.medium === 'can',
    name: iface.name,
    label: `${iface.name}, ${interfaceFacts(iface, linkedTo).medium}`,
    facts: interfaceFacts(iface, linkedTo),
    placement: 'above',
    style: { left: '50%', top: '50%' },
    ...extra,
  };
}

/** A pin on a small stage, with room above for its card. */
function Stage(props: NodePinProps) {
  return (
    <div style={{ position: 'relative', width: '22rem', height: '16rem' }}>
      <NodePin {...props} />
    </div>
  );
}

const ETH: NodeInterface = {
  name: 'eth1',
  medium: 'ethernet',
  edge: 'top',
  address: '10.10.0.11/24',
};

const meta = {
  title: 'Screens/Scenario editor/Topology/NodePin',
  component: Stage,
  args: pinFor(ETH, {}, 'sw-1 eth1'),
} satisfies Meta<typeof Stage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Focus opens the card at once: the play function focuses the pin. */
const focusPin: Story['play'] = ({ canvasElement }) => {
  canvasElement.querySelector<HTMLButtonElement>('.sc-topo-pin')?.focus();
};

/** A linked Ethernet interface: filled, in the Ethernet color. */
export const EthernetLinked: Story = {};

/** A free interface: a ring. */
export const EthernetFree: Story = { args: pinFor({ name: 'eth2', medium: 'ethernet', edge: 'top' }) };

/** Wi-Fi and CAN in their colors; a monitor radio is a dashed ring. */
export const WifiStation: Story = {
  args: pinFor({ name: 'wlan0', medium: 'wifi', role: 'station', edge: 'top' }, {}, 'ap-1 wlan0'),
};
export const WifiMonitor: Story = {
  args: pinFor({ name: 'wlan2', medium: 'wifi', role: 'monitor', edge: 'top' }),
};
export const Can: Story = { args: pinFor({ name: 'can0', medium: 'can', edge: 'bottom', bus: 'can-a' }) };

/** A signal group: a diamond with its count. */
export const SignalGroup: Story = {
  args: {
    medium: 'signal',
    linked: true,
    name: 'Inputs',
    label: 'Inputs, 12 signals, 2 linked',
    facts: signalFacts('Inputs', { total: 12, signals: [{ name: 'LIT101', peer: 'plant-1' }] }, false),
    placement: 'above',
    count: 12,
    countSide: 'start',
    style: { left: '50%', top: '50%' },
  },
};

/** While a link is dragged: valid target and not allowed. */
export const ValidTarget: Story = {
  args: pinFor({ name: 'eth2', medium: 'ethernet', edge: 'top' }, { target: 'valid' }),
};
export const NotAllowed: Story = {
  args: pinFor({ name: 'can0', medium: 'can', edge: 'top' }, { target: 'invalid' }),
};

/** The card of a linked Ethernet interface. */
export const CardEthernetLinked: Story = { play: focusPin };

/** The card of a free interface: what it lacks, and how to link it. */
export const CardFree: Story = {
  args: pinFor({ name: 'eth2', medium: 'ethernet', edge: 'top' }),
  play: focusPin,
};

/** The card of an access point. */
export const CardAccessPoint: Story = {
  args: pinFor({
    name: 'wlan0',
    medium: 'wifi',
    role: 'ap',
    edge: 'bottom',
    ssid: 'plant-wifi',
    security: 'WPA2 personal, passphrase set',
  }),
  play: focusPin,
};

/** A CAN tap's card. */
export const CardCan: Story = {
  args: pinFor({
    name: 'can0',
    medium: 'can',
    edge: 'bottom',
    bus: 'can-a',
  }),
  play: focusPin,
};

/** A signal group's card while running: its signals and their peers. */
export const CardSignals: Story = {
  args: {
    medium: 'signal',
    linked: true,
    name: 'Inputs',
    label: 'Inputs, 12 signals, 2 linked',
    facts: signalFacts(
      'Inputs',
      {
        total: 12,
        signals: [
          { name: 'LIT101', peer: 'plant-1' },
          { name: 'FIT101', peer: 'plant-1' },
        ],
      },
      true,
    ),
    placement: 'above',
    count: 12,
    countSide: 'start',
    style: { left: '50%', top: '50%' },
  },
  play: focusPin,
};
