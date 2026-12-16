import type { TutorialSectionMeta, TutorialTemplate } from './types';

// Sample data for the prototype, generated from tutorials/catalog.yaml and the templates'
// scenario.yaml files. The Markdown and the diagrams are read from tutorials/chapters as they are.

/** The catalog's sections and chapter metadata, in reading order. */
export const SAMPLE_SECTIONS: readonly TutorialSectionMeta[] = [
  {
    id: 'getting-started',
    title: 'Getting Started',
    description:
      "One scenario grown chapter by chapter, from a single physical process to a monitored control loop. Every chapter starts from the previous one's result, so you can join the path at any chapter by trying its scenario.",
    chapters: [
      {
        slug: 'tour',
        minutes: 5,
        title: 'A Tour of Heracles',
        subtitle: 'What a scenario is made of, where things are, and whether your host is ready',
        topics: ['Key Concepts', 'Interface', 'Diagnostics'],
      },
      {
        slug: 'first-process',
        minutes: 5,
        title: 'Your First Process',
        subtitle: 'A water tank simulated by a plant node, deployed and observed',
        topics: ['Plant Node', 'Python Script', 'Signals', 'Deploy', 'Node Logs'],
      },
      {
        slug: 'closing-the-loop',
        minutes: 5,
        title: 'Closing the Loop',
        subtitle: 'A PLC holds the tank at a setpoint with a PID controller',
        topics: ['Controller', 'PID', 'Signals', 'Pause and Resume'],
      },
      {
        slug: 'on-the-network',
        minutes: 5,
        title: 'On the Network',
        subtitle: 'The PLC serves the tank over Modbus TCP to an operator HMI',
        topics: ['Switch', 'Interfaces', 'Modbus TCP', 'Protocols', 'Node Actions'],
      },
      {
        slug: 'watching-the-run',
        minutes: 4,
        title: 'Watching the Run',
        subtitle: 'What the observer recorded, from signal samples to Modbus packets',
        topics: ['Observed Runs', 'Packet Capture', 'Signals'],
      },
      {
        slug: 'monitoring-stack',
        minutes: 5,
        title: 'A Monitoring Stack',
        subtitle: "Telegraf, InfluxDB and Grafana chart the tank's history",
        topics: ['Telegraf', 'InfluxDB', 'Grafana', 'Published Ports', 'Scenario Files'],
      },
    ],
  },
  {
    id: 'processes',
    title: 'Processes and Control Logic',
    description:
      'Modelling physical processes and writing the control logic around them: multi-variable models, the IEC 61131-3 block library, coupled processes, co-simulated FMUs, and a real OpenPLC runtime. Each chapter stands on its own.',
    chapters: [
      {
        slug: 'modelling-a-plant',
        minutes: 6,
        title: 'Modelling a Plant',
        subtitle: 'A heated tank with two state variables, and choosing the integration step',
        topics: ['Plant Node', 'Python Script', 'Signals', 'Integration Step'],
      },
      {
        slug: 'fmu-plant',
        minutes: 4,
        title: 'Co-simulating an FMU',
        subtitle: 'The tank as a Functional Mock-up Unit, behind the same PLC',
        topics: ['Plant Node', 'FMU', 'Co-simulation'],
      },
      {
        slug: 'the-block-library',
        minutes: 7,
        title: 'The Block Library',
        subtitle: 'A batch sequence built from IEC 61131-3 timers, edges, ramps and filters',
        topics: ['Controller', 'Function Blocks', 'Sequences', 'Alarms'],
      },
      {
        slug: 'coupled-processes',
        minutes: 6,
        title: 'Coupled Processes',
        subtitle: 'Two tanks in cascade, held by a cascade controller',
        topics: ['Plant Node', 'Signals', 'PID', 'Cascade Control'],
      },
      {
        slug: 'openplc-plc',
        minutes: 5,
        title: 'A Real PLC with OpenPLC',
        subtitle: 'A Structured Text program on the OpenPLC Runtime, on the same field bus',
        topics: ['OpenPLC', 'Structured Text', 'Located Variables', 'PLC Program'],
      },
    ],
  },
  {
    id: 'protocols',
    title: 'Industrial Protocols',
    description:
      'The protocols of the plant floor, each on the same tank: Modbus over TCP and over a serial line, OPC UA, EtherNet/IP, IEC 61850 GOOSE and MMS, CANopen on a CAN bus, and a real SCADA polling the PLC. Each chapter stands on its own.',
    chapters: [
      {
        slug: 'modbus-in-depth',
        minutes: 7,
        title: 'Modbus TCP in Depth',
        subtitle: 'Every Modbus address space, float byte order, and a setpoint written from a shell',
        topics: ['Modbus TCP', 'Registers', 'Byte Order', 'Protocols'],
      },
      {
        slug: 'opc-ua',
        minutes: 6,
        title: 'OPC UA',
        subtitle: 'Named, typed nodes served by the PLC, browsed and written by a client',
        topics: ['OPC UA', 'Node Ids', 'Protocols'],
      },
      {
        slug: 'ethernet-ip',
        minutes: 3,
        title: 'EtherNet/IP',
        subtitle: 'The tank as CIP tags, read and written by tag name',
        topics: ['EtherNet/IP', 'CIP', 'Tags'],
      },
      {
        slug: 'goose',
        minutes: 7,
        title: 'IEC 61850 GOOSE',
        subtitle: 'A protection relay trips a breaker by GOOSE, and an IED reports to SCADA over MMS',
        topics: ['GOOSE', 'IEC 61850', 'MMS', 'Container Security'],
      },
      {
        slug: 'canopen',
        minutes: 5,
        title: 'CANopen on a CAN Bus',
        subtitle: 'The PLC drives the tank through a remote I/O module over CANopen',
        topics: ['CANopen', 'CAN Bus', 'SDO', 'Signals'],
      },
      {
        slug: 'scada-hmi',
        minutes: 4,
        title: 'SCADA and HMI',
        subtitle: "A FUXA operator screen on the PLC's Modbus registers",
        topics: ['FUXA', 'SCADA', 'Published Ports'],
      },
    ],
  },
  {
    id: 'network',
    title: 'Wired Networks',
    description:
      'Real Linux networking under each scenario: switching, VLANs and mirroring, spanning tree, static and dynamic routing, gateway redundancy, firewalling and NAT, VPNs, and the ways a scenario reaches the outside world. Each chapter stands on its own.',
    chapters: [
      {
        slug: 'l2-switching',
        minutes: 4,
        title: 'L2 Switching',
        subtitle: 'Linux bridges, an uplink between switches, and what reaches what',
        topics: ['Switch', 'Bridging', 'Interfaces', 'Ethernet'],
      },
      {
        slug: 'vlans-and-mirroring',
        minutes: 4,
        title: 'VLANs and Port Mirroring',
        subtitle: 'Hosts split into 802.1Q VLANs, and every port mirrored to Wireshark',
        topics: ['VLAN', 'Port Mirroring', 'Wireshark', 'Switch'],
      },
      {
        slug: 'spanning-tree',
        minutes: 3,
        title: 'Spanning Tree',
        subtitle: 'A redundant link between switches, and STP blocking the loop',
        topics: ['STP', 'Redundancy', 'Switch'],
      },
      {
        slug: 'routing',
        minutes: 3,
        title: 'Routing',
        subtitle: 'A router-on-a-stick between VLANs, and static routes to a second router',
        topics: ['Router', 'VLAN', 'Static Routes', 'Gateways'],
      },
      {
        slug: 'dynamic-routing',
        minutes: 4,
        title: 'Dynamic Routing with OSPF',
        subtitle: 'Three routers learn their routes from each other and reroute around a failure',
        topics: ['Router', 'OSPF', 'FRR', 'Dynamic Routing'],
      },
      {
        slug: 'gateway-redundancy',
        minutes: 3,
        title: 'Gateway Redundancy with VRRP',
        subtitle: 'Two routers share a virtual gateway, and one takes over when the other fails',
        topics: ['Router', 'VRRP', 'Redundancy', 'Node Actions'],
      },
      {
        slug: 'firewall-nat',
        minutes: 5,
        title: 'Firewall, NAT and Rate Limiting',
        subtitle: 'A default-deny allowlist, port forwarding, hairpin NAT and a rate limit',
        topics: ['Firewall', 'NAT', 'Port Forwarding', 'Rate Limiting'],
      },
      {
        slug: 'site-to-site-vpn',
        minutes: 3,
        title: 'Site-to-Site VPN',
        subtitle: 'Two remote LANs joined by a WireGuard tunnel',
        topics: ['VPN', 'WireGuard', 'Router', 'Encryption'],
      },
      {
        slug: 'names-and-the-outside-world',
        minutes: 4,
        title: 'Names and the Outside World',
        subtitle: 'A scenario DNS, a proxy to one real service, and an internet gateway',
        topics: ['DNS', 'Egress', 'Proxy', 'Internet Gateway'],
      },
    ],
  },
  {
    id: 'wireless',
    title: 'Wireless',
    description:
      'Simulated 802.11 radios with the real Linux access point and client daemons: association and security modes, access control, bridging to the wire, 802.1X with RADIUS, mesh, and monitor mode. Each chapter stands on its own, and needs the wireless profile.',
    chapters: [
      {
        slug: 'wifi-basics',
        minutes: 3,
        title: 'Wi-Fi Association',
        subtitle: 'A field tablet joins a WPA2 access point',
        topics: ['Wi-Fi', 'Access Point', 'Station', 'WPA2', 'WPA3'],
      },
      {
        slug: 'wifi-access-control',
        minutes: 3,
        title: 'Wi-Fi Access Control',
        subtitle: 'A hidden network that admits one MAC address, and an intruder that knows the passphrase',
        topics: ['Hidden SSID', 'MAC Allowlist', 'Wi-Fi'],
      },
      {
        slug: 'wifi-bridge',
        minutes: 3,
        title: 'Bridging Wi-Fi to the Wire',
        subtitle: 'The HMI polls the PLC over Modbus TCP from a wireless tablet',
        topics: ['Wi-Fi', 'Bridging', 'Switch', 'Modbus TCP'],
      },
      {
        slug: 'wifi-enterprise',
        minutes: 4,
        title: 'Enterprise Wi-Fi',
        subtitle: 'WPA2-Enterprise with a RADIUS server and per-user credentials',
        topics: ['802.1X', 'RADIUS', 'PEAP', 'EAP-TTLS', 'Wi-Fi'],
      },
      {
        slug: 'wifi-mesh',
        minutes: 2,
        title: 'Mesh Networking',
        subtitle: 'Three remote stations on an 802.11s mesh secured by SAE',
        topics: ['Mesh', '802.11s', 'SAE', 'Wi-Fi'],
      },
      {
        slug: 'wifi-monitor',
        minutes: 3,
        title: 'Monitor Mode',
        subtitle: 'A passive listener reads the 802.11 frames of a plant network',
        topics: ['Monitor Mode', 'Wireshark', 'Wi-Fi', 'WPA2'],
      },
    ],
  },
];

/** A summary of every scenario template, keyed by id. */
export const SAMPLE_TEMPLATES: Readonly<Record<string, TutorialTemplate>> = {
  canopen: {
    id: 'canopen',
    name: 'CANopen on a CAN Bus',
    description:
      'The PLC reads and drives the tank through a remote I/O module over CANopen, on a simulated CAN bus.',
    icon: 'CircuitBoard',
    nodes: 3,
    requirements: ['can'],
  },
  'closing-the-loop': {
    id: 'closing-the-loop',
    name: 'Closing the Loop',
    description: 'A PLC holds the tank at a setpoint with a PID controller, wired to it through signals.',
    icon: 'GlassWater',
    nodes: 2,
    requirements: [],
  },
  'coupled-processes': {
    id: 'coupled-processes',
    name: 'Coupled Processes',
    description:
      'Two tanks in cascade, one draining into the other through a metered pipe, held by a cascade controller.',
    icon: 'Layers',
    nodes: 3,
    requirements: [],
  },
  'dynamic-routing': {
    id: 'dynamic-routing',
    name: 'Dynamic Routing with OSPF',
    description:
      'Three routers in a triangle learn their routes from each other with OSPF, and reroute when a link fails.',
    icon: 'Waypoints',
    nodes: 5,
    requirements: [],
  },
  'ethernet-ip': {
    id: 'ethernet-ip',
    name: 'EtherNet/IP',
    description:
      'The PLC serves the tank as EtherNet/IP tags, read by an HMI client, with a writable setpoint tag.',
    icon: 'Cpu',
    nodes: 4,
    requirements: [],
  },
  'firewall-nat': {
    id: 'firewall-nat',
    name: 'Firewall, NAT and Rate Limiting',
    description:
      'A firewall with port forwarding, hairpin NAT, a default-deny allowlist that logs what it drops, and a rate limit.',
    icon: 'Shield',
    nodes: 5,
    requirements: [],
  },
  'first-process': {
    id: 'first-process',
    name: 'Your First Process',
    description: 'A water tank draining through an open outlet, simulated by a plant node.',
    icon: 'GlassWater',
    nodes: 1,
    requirements: [],
  },
  'fmu-plant': {
    id: 'fmu-plant',
    name: 'Co-simulating an FMU',
    description:
      'The Getting Started tank as an FMI 2.0 co-simulation FMU, held at its setpoint by the same PLC.',
    icon: 'Box',
    nodes: 2,
    requirements: [],
  },
  'gateway-redundancy': {
    id: 'gateway-redundancy',
    name: 'Gateway Redundancy with VRRP',
    description:
      'Two routers share virtual gateway addresses with VRRP, so the hosts keep their gateway when one router fails.',
    icon: 'Router',
    nodes: 6,
    requirements: [],
  },
  goose: {
    id: 'goose',
    name: 'IEC 61850 GOOSE',
    description:
      'A protection relay publishes a trip by GOOSE to a breaker, and an IED with a real IEC 61850 model reports it to SCADA over MMS.',
    icon: 'Zap',
    nodes: 7,
    requirements: [],
  },
  'l2-switching': {
    id: 'l2-switching',
    name: 'L2 Switching',
    description:
      'Two switches joined by an uplink, an isolated switch and an empty one: plain Linux bridging.',
    icon: 'Network',
    nodes: 9,
    requirements: [],
  },
  'modbus-in-depth': {
    id: 'modbus-in-depth',
    name: 'Modbus TCP in Depth',
    description:
      'A PLC serving registers, coils and discrete inputs over Modbus TCP, and taking its setpoint from an operator.',
    icon: 'Network',
    nodes: 4,
    requirements: [],
  },
  'modelling-a-plant': {
    id: 'modelling-a-plant',
    name: 'Modelling a Plant',
    description: 'A heated tank with two state variables, draining and cooling towards the room.',
    icon: 'Thermometer',
    nodes: 1,
    requirements: [],
  },
  'monitoring-stack': {
    id: 'monitoring-stack',
    name: 'A Monitoring Stack',
    description: 'Telegraf polls the PLC over Modbus TCP into InfluxDB, and Grafana charts the tank.',
    icon: 'ChartLine',
    nodes: 7,
    requirements: [],
  },
  'names-and-the-outside-world': {
    id: 'names-and-the-outside-world',
    name: 'Names and the Outside World',
    description:
      'A scenario DNS, a proxy to one real service, and an internet gateway, against nodes with no egress of their own.',
    icon: 'Globe',
    nodes: 6,
    requirements: [],
  },
  'on-the-network': {
    id: 'on-the-network',
    name: 'On the Network',
    description: 'The PLC serves the tank over Modbus TCP to an operator HMI on the plant network.',
    icon: 'Network',
    nodes: 4,
    requirements: [],
  },
  'opc-ua': {
    id: 'opc-ua',
    name: 'OPC UA',
    description:
      'The PLC publishes the tank as OPC UA nodes, read by an HMI client, with a writable setpoint.',
    icon: 'Share2',
    nodes: 4,
    requirements: [],
  },
  'openplc-plc': {
    id: 'openplc-plc',
    name: 'A Real PLC with OpenPLC',
    description: 'The tank held at its setpoint by a Structured Text program on the OpenPLC Runtime.',
    icon: 'CircuitBoard',
    nodes: 2,
    requirements: ['openplc'],
  },
  routing: {
    id: 'routing',
    name: 'Routing',
    description:
      'A router-on-a-stick between two VLANs, and a second router beyond it reached by static routes.',
    icon: 'Route',
    nodes: 6,
    requirements: [],
  },
  'scada-hmi': {
    id: 'scada-hmi',
    name: 'SCADA and HMI',
    description:
      'A FUXA SCADA/HMI polls the PLC over Modbus TCP and shows the tank on an operator screen you draw.',
    icon: 'MonitorSmartphone',
    nodes: 4,
    requirements: [],
  },
  'site-to-site-vpn': {
    id: 'site-to-site-vpn',
    name: 'Site-to-Site VPN',
    description: 'Two gateways joining two remote LANs over a WireGuard tunnel.',
    icon: 'Lock',
    nodes: 4,
    requirements: [],
  },
  'spanning-tree': {
    id: 'spanning-tree',
    name: 'Spanning Tree',
    description: 'Two switches joined by two links, with spanning tree blocking the loop.',
    icon: 'Repeat',
    nodes: 4,
    requirements: [],
  },
  'the-block-library': {
    id: 'the-block-library',
    name: 'The Block Library',
    description: 'A batch sequence that fills, holds and drains a tank, built from IEC 61131-3 blocks.',
    icon: 'Workflow',
    nodes: 2,
    requirements: [],
  },
  'vlans-and-mirroring': {
    id: 'vlans-and-mirroring',
    name: 'VLANs and Port Mirroring',
    description: 'Hosts on 802.1Q VLANs of one switch, with a port mirrored to a Wireshark node.',
    icon: 'Split',
    nodes: 5,
    requirements: [],
  },
  'wifi-access-control': {
    id: 'wifi-access-control',
    name: 'Wi-Fi Access Control',
    description:
      "A hidden network that admits only the tablet's MAC address, and an intruder that knows the passphrase.",
    icon: 'ShieldCheck',
    nodes: 3,
    requirements: ['wireless'],
  },
  'wifi-basics': {
    id: 'wifi-basics',
    name: 'Wi-Fi Association',
    description: 'A field tablet joins a WPA2 access point on a simulated 802.11 radio.',
    icon: 'Wifi',
    nodes: 2,
    requirements: ['wireless'],
  },
  'wifi-bridge': {
    id: 'wifi-bridge',
    name: 'Bridging Wi-Fi to the Wire',
    description:
      'The HMI polls the PLC over Modbus TCP from a wireless tablet, bridged onto the plant switch.',
    icon: 'Router',
    nodes: 4,
    requirements: ['wireless'],
  },
  'wifi-enterprise': {
    id: 'wifi-enterprise',
    name: 'Enterprise Wi-Fi',
    description:
      'WPA2-Enterprise with a RADIUS server, two users with their own credentials, and a contractor the server does not know.',
    icon: 'KeyRound',
    nodes: 5,
    requirements: ['wireless'],
  },
  'wifi-mesh': {
    id: 'wifi-mesh',
    name: 'Mesh Networking',
    description: 'Three remote stations join an 802.11s mesh secured by SAE, with no access point.',
    icon: 'Share2',
    nodes: 3,
    requirements: ['wireless'],
  },
  'wifi-monitor': {
    id: 'wifi-monitor',
    name: 'Monitor Mode',
    description:
      'A Wireshark node with a radio in monitor mode captures the 802.11 frames of a tablet and its access point.',
    icon: 'Radar',
    nodes: 3,
    requirements: ['wireless'],
  },
};
