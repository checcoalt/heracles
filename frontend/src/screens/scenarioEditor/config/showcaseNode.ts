import { CpuIcon } from '../../../icons';
import { DEFAULT_TRAITS } from '../../../features/nodeTypes/vmTraits';
import type { TopologyNodeData } from '../topology/types';
import type { TabId } from './nodeConfig';
import { withConfig } from './sampleConfig';

/** Every tab of the dialog, in order: no single node kind has them all. */
export const ALL_TABS: readonly TabId[] = [
  'overview',
  'interfaces',
  'container',
  'security',
  'vm',
  'hardware',
  'openplc',
  'plant',
  'controller',
  'proxy',
  'dns',
  'network',
  'signals',
  'protocols',
  'actor',
];

const base = withConfig({
  name: 'showcase-1',
  type: 'Showcase node',
  category: 'control',
  icon: CpuIcon,
  interfaces: [],
});

/** A node with every field of every tab filled, for the showcase story. */
export const SHOWCASE_NODE: TopologyNodeData = {
  ...base,
  interfaces: [
    {
      name: 'eth1',
      medium: 'ethernet',
      edge: 'top',
      address: '10.10.0.11/24',
      mac: '02:42:0a:0a:00:0b',
    },
    {
      name: 'wlan0',
      medium: 'wifi',
      edge: 'top',
      role: 'ap',
      address: '10.20.0.1/24',
      ssid: 'plant-wifi',
      frequencyMhz: 2412,
      security: 'wpa2-psk',
      passphrase: 'stored',
      pmf: true,
      bridge: 'eth1',
      macFilter: 'allow',
      macList: ['02:42:0a:14:00:15', '02:42:0a:14:00:16'],
    },
    { name: 'can0', medium: 'can', edge: 'bottom', bus: 'can-a' },
  ],
  config: {
    ...base.config,
    // OpenPLC, so Signals shows the located variables; Container then lists only additions.
    runner: 'openplc',
    url: 'http://10.10.0.11:8080',
    gateway: '10.10.0.1',
    resolver: 'dns-1',
    draft: {
      ...base.config.draft,
      image: {
        source: 'ref',
        ref: 'ghcr.io/octo-lab/historian:2.4',
        dockerfile: '',
        ports: ['8080:80/tcp'],
        mounts: ['data/:/var/lib/historian'],
        actor: true,
        egress: 'allowlist',
        allow: ['pypi.org:443', '10.0.0.0/8:502'],
        cpu: '1.5',
        memoryMib: 512,
        cpuset: '0-1',
        readonlyRootfs: true,
        capAdd: ['NET_ADMIN', 'NET_RAW'],
        user: '1000:1000',
        pidsLimit: 256,
        cmd: ['--config', '/etc/historian.yaml'],
        env: ['LOG_LEVEL=info', 'DB_PASSWORD=***'],
      },
      vm: {
        disk: 'win10-eng.qcow2',
        // A Windows guest: SATA disk and graphical console.
        ...DEFAULT_TRAITS,
        diskBus: 'sata',
        display: 'graphical',
        firmware: 'uefi',
        nic: 'e1000',
        usbImage: '',
        cpu: 2,
        memoryMib: 4096,
        readyPort: 3389,
      },
    },
    seedFiles: ['historian/config.yaml /etc/historian.yaml'],
    usernsMode: 'host',
    allowNewPrivileges: false,
    securityOpt: ['seccomp=default.json'],
    openplc: { program: 'plc/plc1.st', stepMs: 100 },
    plant: { model: 'script', file: 'plc/plant.py', stepMs: 50 },
    controller: { script: 'ctrl/pid.py', stepMs: 100 },
    proxy: { upstream: 'historian.corp.example', ports: ['443', '8443'] },
    dns: [
      { name: 'historian.plant.lan', target: 'historian.eth1' },
      { name: 'scada.plant.lan', target: '10.10.0.21' },
    ],
    network: {
      ...base.config.network,
      router: true,
      vlans: [
        { iface: 'eth1', mode: 'access', ids: '10' },
        { iface: 'eth3', mode: 'trunk', ids: '10,20' },
      ],
      stp: true,
      mirrors: [{ source: 'eth1', to: 'eth4', direction: 'both' }],
      routerId: '10.255.0.1',
      protocols: ['static', 'ospf', 'bgp', 'vrrp'],
      routes: [{ destination: '10.30.0.0/24', via: '10.10.0.2' }],
      interfaces: {
        ospf: [
          { iface: 'eth1', area: '0', cost: '10' },
          { iface: 'eth2', area: '0', cost: '10', passive: 'passive' },
        ],
      },
      redistribute: { ospf: ['connected', 'bgp'], bgp: ['ospf'] },
      ospfKey: 'stored',
      bgpAsn: 65001,
      bgpNeighbors: [{ address: '10.10.0.2', asn: '65002' }],
      vrrp: [{ iface: 'eth1', vrid: '10', ips: '10.10.0.254', priority: '100' }],
      customLines: ['log syslog informational'],
      firewall: true,
      forwardAllow: [
        { in: 'eth1', out: 'eth2', protocol: 'tcp', src: '10.10.0.0/24', port: '502' },
        { in: 'eth2', out: 'eth1', protocol: 'tcp', dst: '10.10.0.21', port: '443' },
      ],
      nat: 'eth1',
      dnat: [{ port: '8080', destIp: '10.10.0.21', destPort: '80' }],
      rateLimits: [{ iface: 'eth2', rate: '10mbit' }],
      logDrops: true,
      wireguard: true,
      wgPort: 51820,
      wgAddress: '10.99.0.1/24',
      wgKey: 'stored',
      wgPeers: [{ key: 'Zm9vYmFyYmF6cXV4', allowed: '10.99.0.2/32', endpoint: '203.0.113.5:51820' }],
    },
    hardware: { port: 'enp3s0', mode: 'macvlan' },
    inputs: [
      { signal: 'LIT101.level', at: '%IW0' },
      { signal: 'FIT101.flow', at: '%IW1' },
      { signal: 'P101.cmd', at: '%IW2' },
    ],
    outputs: [
      { signal: 'MV101.cmd', at: '%QX0.0' },
      { signal: 'P101.run', at: '%QX0.1' },
    ],
    protocols: [
      {
        id: 'modbus-1',
        protocol: 'modbus_tcp',
        role: 'server',
        settings: { port: '502', interval: '1.0' },
        signals: [
          { signal: 'LIT101.level', address: 'hr:0:input:auto:1' },
          { signal: 'MV101.cmd', address: 'coil:0:output' },
        ],
      },
      {
        id: 'opcua-1',
        protocol: 'opcua',
        role: 'server',
        settings: { port: '4840', interval: '0.5' },
        signals: [{ signal: 'LIT101.level', address: 'ns=2;s=LIT101:float32:input' }],
      },
    ],
    providers: [
      {
        name: 'openai',
        model: 'gpt-5-mini',
        baseUrl: 'https://api.openai.com/v1',
        key: 'stored',
        exportKey: false,
        allowHttp: false,
      },
      {
        name: 'local',
        model: 'llama3.1',
        baseUrl: 'http://127.0.0.1:11434/v1',
        key: '',
        exportKey: false,
        allowHttp: true,
      },
    ],
  },
};
