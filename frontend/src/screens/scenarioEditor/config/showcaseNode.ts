import { create } from '@bufbuild/protobuf';
import { durationFromMs } from '@bufbuild/protobuf/wkt';
import { NodeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import { CpuIcon } from '../../../icons';
import type { TopologyNodeData } from '../topology/types';
import type { TabId } from './nodeConfig';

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

/** A node with every field of every tab filled, for the showcase story. */
export const SHOWCASE_NODE: TopologyNodeData = {
  name: 'showcase-1',
  type: 'Showcase node',
  category: 'control',
  icon: CpuIcon,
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
  // Every part a node can have, though no runtime has them all.
  wire: create(NodeSchema, {
    // OpenPLC, so Signals shows the located variables; Container then lists only additions.
    runtime: 'openplc',
    category: 'control',
    url: 'http://10.10.0.11:8080',
    gateway: '10.10.0.1',
    resolver: 'dns-1',
    image: { source: { case: 'ref', value: 'ghcr.io/octo-lab/historian:2.4' } },
    publishedPorts: ['8080:80/tcp'],
    binds: ['files/historian/config.yaml:/etc/historian.yaml:copy', '/srv/historian:/var/lib/historian:rw'],
    actor: true,
    egress: { mode: 'allowlist', allow: ['pypi.org:443', '10.0.0.0/8:502'] },
    resources: { cpu: 1.5, memoryMib: 512, cpuset: '0-1' },
    security: {
      user: '1000:1000',
      readonlyRootfs: true,
      pidsLimit: 256n,
      capAdd: ['NET_ADMIN', 'NET_RAW'],
      usernsMode: 'host',
      securityOpt: ['seccomp=default.json'],
    },
    cmd: ['--config', '/etc/historian.yaml'],
    env: ['LOG_LEVEL=info', 'DB_PASSWORD=***'],
    // A Windows guest: SATA disk and graphical console.
    vm: {
      disk: 'win10-eng.qcow2',
      diskBus: 'sata',
      display: 'graphical',
      firmware: 'uefi',
      nic: 'e1000',
      cpu: 2,
      memoryMib: 4096,
      readyPort: 3389,
    },
    openplc: {
      program: 'files/plc/plc1.st',
      step: durationFromMs(100),
      inputs: ['LIT101.level', 'FIT101.flow', 'P101.cmd'],
      outputs: ['MV101.cmd', 'P101.run'],
      io: {
        'LIT101.level': '%IW0',
        'FIT101.flow': '%IW1',
        'P101.cmd': '%IW2',
        'MV101.cmd': '%QX0.0',
        'P101.run': '%QX0.1',
      },
    },
    plant: { source: { case: 'script', value: 'files/plc/plant.py' }, step: durationFromMs(50) },
    controller: { script: 'ctrl/pid.py', step: durationFromMs(100) },
    proxy: { upstream: 'historian.corp.example', ports: [443, 8443] },
    dns: {
      records: { 'historian.plant.lan': 'historian.eth1', 'scada.plant.lan': '10.10.0.21' },
    },
    networkDevice: {
      router: true,
      vlans: [
        { iface: 'eth1', mode: 'access', vlanIds: [10] },
        {
          iface: 'eth3',
          mode: 'trunk',
          vlanIds: [10, 20],
          addresses: [{ vlanId: 20, address: '10.0.20.1/24' }],
        },
      ],
      stp: true,
      mirrors: [{ from: 'eth1', to: 'eth4', direction: 'both' }],
      routes: [{ destination: '10.30.0.0/24', via: '10.10.0.2' }],
      routing: {
        routerId: '10.255.0.1',
        ospf: {
          interfaces: [
            { iface: 'eth1', area: '0', cost: 10, network: 'point-to-point' },
            { iface: 'eth2', area: '0', cost: 10, passive: true },
          ],
          redistribute: ['connected', 'bgp'],
          auth: { keyId: 1, key: 'stored' },
        },
        bgp: {
          asn: 65001,
          neighbors: [
            {
              address: '10.10.0.2',
              remoteAsn: 65002,
              password: 'stored',
              prefixesIn: ['10.20.0.0/24'],
              prefixesOut: ['10.10.0.0/24'],
              maxPrefix: 100,
            },
          ],
          networks: ['10.10.0.0/24'],
          redistribute: ['ospf'],
        },
        rip: { interfaces: [{ iface: 'eth1' }], auth: { mode: 'md5', key: 'stored' } },
        isis: {
          net: '49.0001.0100.1000.0001.00',
          level: 'level-2',
          interfaces: [{ iface: 'eth1', metric: 20, network: 'point-to-point' }],
          auth: { mode: 'text', key: 'stored' },
        },
        vrrp: [
          { iface: 'eth1', vrid: 10, virtualIps: ['10.10.0.254/24'], priority: 100, preempt: true },
          { iface: 'eth3.20', vrid: 20, virtualIps: ['10.0.20.254/24'], preempt: false, version: 2 },
        ],
      },
      customLines: ['ip route add blackhole 10.99.0.0/16'],
      firewall: true,
      forwardAllow: [
        { inIface: 'eth1', outIface: 'eth2', protocol: 'tcp', srcIp: '10.10.0.0/24', dstPort: 502 },
        { inIface: 'eth2', outIface: 'eth1', protocol: 'tcp', dstIp: '10.10.0.21', dstPort: 443 },
      ],
      nat: 'eth1',
      dnat: [{ port: 8080, destIp: '10.10.0.21', destPort: 80 }],
      rateLimit: [{ iface: 'eth2', rate: '10mbit' }],
      logDrops: true,
      vpn: {
        listenPort: 51820,
        address: '10.99.0.1/24',
        privateKey: 'stored',
        peers: [
          {
            publicKey: 'Zm9vYmFyYmF6cXV4',
            allowedIps: '10.99.0.2/32',
            endpoint: '203.0.113.5:51820',
            persistentKeepalive: 25,
          },
        ],
      },
    },
    hardware: { port: 'enp3s0', mode: 'macvlan' },
    protocols: [
      {
        protocol: 'modbus_tcp',
        role: 'server',
        config: { port: '502', interval: '1.0' },
        signals: { 'LIT101.level': 'hr:0:input:auto:1', 'MV101.cmd': 'coil:0:output' },
      },
      {
        protocol: 'opcua',
        role: 'server',
        config: { port: '4840', interval: '0.5' },
        signals: { 'LIT101.level': 'ns=2;s=LIT101:float32:input' },
      },
    ],
    modelProviders: [
      { name: 'openai', model: 'gpt-5-mini', baseUrl: 'https://api.openai.com/v1', apiKey: 'stored' },
      { name: 'local', model: 'llama3.1', baseUrl: 'http://127.0.0.1:11434/v1', allowInsecureHttp: true },
    ],
  }),
};
