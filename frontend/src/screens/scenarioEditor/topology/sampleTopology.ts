import { ActivityIcon, CpuIcon, DropletIcon, MonitorIcon, NetworkIcon, WifiIcon } from '../../../icons';
import { withConfig } from '../config/sampleConfig';
import type { SceneBus, SceneLink, PlacedNode } from './TopologyScene';
import type { NodeInterface, TopologyNodeData } from './types';

const eth = (name: string, edge: 'top' | 'bottom', more: Partial<NodeInterface> = {}): NodeInterface => ({
  name,
  medium: 'ethernet',
  edge,
  ...more,
});

/** A switch with four ports below. */
export const SWITCH: TopologyNodeData = withConfig({
  name: 'sw-1',
  type: 'Switch',
  category: 'network',
  icon: NetworkIcon,
  interfaces: [
    eth('eth1', 'bottom', { linkedTo: 'plc-1 eth1' }),
    eth('eth2', 'bottom'),
    eth('eth3', 'bottom', { linkedTo: 'hmi-1 eth1' }),
    eth('eth4', 'bottom', { linkedTo: 'ap-1 eth1' }),
  ],
});

/** A PLC with two Ethernet ports, a CAN tap and both signal groups. */
export const PLC: TopologyNodeData = withConfig({
  name: 'plc-1',
  type: 'OpenPLC',
  category: 'control',
  icon: CpuIcon,
  interfaces: [
    eth('eth1', 'top', {
      linkedTo: 'sw-1 eth1',
      address: '10.10.0.11/24',
      gateway: '10.10.0.1',
      mac: '02:42:0a:0a:00:0b',
    }),
    eth('eth2', 'top'),
    {
      name: 'can0',
      medium: 'can',
      edge: 'bottom',
      bus: 'can-a',
      bitrate: '500 kbit/s',
      members: ['plc-1', 'ecu-1'],
    },
  ],
  inputs: {
    total: 12,
    signals: [
      { name: 'LIT101', peer: 'plant-1' },
      { name: 'FIT101', peer: 'plant-1' },
      { name: 'AIT201', peer: 'plant-1' },
    ],
  },
  outputs: {
    total: 8,
    signals: [
      { name: 'MV101', peer: 'plant-1' },
      { name: 'P101', peer: 'plant-1' },
    ],
  },
});

export const HMI: TopologyNodeData = withConfig({
  name: 'hmi-1',
  type: 'HMI',
  runtime: 'vm',
  category: 'engineering',
  icon: MonitorIcon,
  interfaces: [eth('eth1', 'top', { linkedTo: 'sw-1 eth3', address: '10.10.0.21/24' })],
});

export const ACCESS_POINT: TopologyNodeData = withConfig({
  name: 'ap-1',
  type: 'Access point',
  category: 'network',
  icon: WifiIcon,
  interfaces: [
    eth('eth1', 'top', { linkedTo: 'sw-1 eth4' }),
    {
      name: 'wlan0',
      medium: 'wifi',
      role: 'ap',
      edge: 'bottom',
      ssid: 'plant-wifi',
      channel: '6, 2437 MHz',
      security: 'WPA2 personal, passphrase set',
      linkedTo: 'flow-3 wlan0',
    },
  ],
});

export const ECU: TopologyNodeData = withConfig({
  name: 'ecu-1',
  type: 'CAN ECU',
  category: 'control',
  icon: CpuIcon,
  interfaces: [{ name: 'can0', medium: 'can', edge: 'top', bus: 'can-a', bitrate: '500 kbit/s' }],
});

export const STATION: TopologyNodeData = withConfig({
  name: 'flow-3',
  type: 'Wi-Fi sensor',
  category: 'field',
  icon: ActivityIcon,
  interfaces: [
    {
      name: 'wlan0',
      medium: 'wifi',
      role: 'station',
      edge: 'top',
      ssid: 'plant-wifi',
      linkedTo: 'ap-1 wlan0',
    },
  ],
});

/** A plant model feeding the PLC's inputs and driven by its outputs. */
export const PLANT: TopologyNodeData = withConfig({
  name: 'plant-1',
  type: 'Plant model',
  category: 'field',
  icon: DropletIcon,
  interfaces: [],
  inputs: {
    total: 2,
    signals: [
      { name: 'MV101', peer: 'plc-1' },
      { name: 'P101', peer: 'plc-1' },
    ],
  },
  outputs: {
    total: 3,
    signals: [
      { name: 'LIT101', peer: 'plc-1' },
      { name: 'FIT101', peer: 'plc-1' },
      { name: 'AIT201', peer: 'plc-1' },
    ],
  },
});

const agent = withConfig({
  name: 'kali-agent',
  type: 'Kali attacker',
  category: 'attack',
  icon: ActivityIcon,
  interfaces: [eth('eth1', 'top', { linkedTo: 'sw-1 eth2' })],
});
/** An attacker driven by a model: the actor badge. */
export const ACTOR: TopologyNodeData = {
  ...agent,
  config: {
    ...agent.config,
    draft: { ...agent.config.draft, image: { ...agent.config.draft.image, actor: true } },
  },
};

/** The scene of the mockup, at near zoom (240 by 80 cards). */
export const NEAR_NODES: readonly PlacedNode[] = [
  { node: SWITCH, x: 300, y: 60 },
  { node: PLC, x: 20, y: 260, selected: true },
  { node: HMI, x: 300, y: 260 },
  { node: ACCESS_POINT, x: 580, y: 260 },
  { node: ECU, x: 300, y: 480 },
  { node: STATION, x: 580, y: 480 },
];

export const LINKS: readonly SceneLink[] = [
  { a: { node: 'sw-1', iface: 'eth1' }, b: { node: 'plc-1', iface: 'eth1' } },
  { a: { node: 'sw-1', iface: 'eth3' }, b: { node: 'hmi-1', iface: 'eth1' } },
  { a: { node: 'sw-1', iface: 'eth4' }, b: { node: 'ap-1', iface: 'eth1' } },
  { a: { node: 'ap-1', iface: 'wlan0' }, b: { node: 'flow-3', iface: 'wlan0' } },
];

export const NEAR_BUSES: readonly SceneBus[] = [
  {
    name: 'can-a',
    bitrate: '500 kbit/s',
    x: 40,
    y: 420,
    width: 420,
    taps: [
      { node: 'plc-1', iface: 'can0' },
      { node: 'ecu-1', iface: 'can0' },
    ],
  },
];

/** The same topology far away: symbols centered where the cards were. */
export const FAR_NODES: readonly PlacedNode[] = NEAR_NODES.map((n) => ({
  ...n,
  x: n.x + 80,
  selected: false,
}));
