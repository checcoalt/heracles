import { create } from '@bufbuild/protobuf';
import { ProtocolTypeSchema, type ProtocolType } from '../../../api/generated/heracles/v1/management_pb';
import {
  NodeSchema,
  Runtime,
  type Node,
  NodeTypeSchema,
} from '../../../api/generated/heracles/v1/topology_pb';
import { newDraft } from '../../../features/nodeTypes/nodeTypeForm';
import type { LibraryType, NodeRuntime } from '../types';
import type { NodeConfig, RunnerKind } from './configTypes';
import { EMPTY_NETWORK } from './nodeConfig';

/** A few protocols of the library, with the kinds of role and setting a descriptor can hold. */
export const SAMPLE_PROTOCOLS: readonly ProtocolType[] = [
  create(ProtocolTypeSchema, {
    id: 'canopen',
    ui: { label: 'CANopen' },
    roles: [
      { id: 'slave', label: 'Slave' },
      { id: 'master', label: 'Master' },
    ],
    config: [
      { key: 'bus', label: 'CAN bus', kind: 'can_bus', required: true },
      { key: 'target', label: 'Target node', kind: 'bus_member', required: true, roles: ['master'] },
    ],
    signals: { address: { template: 'sdo:{index}:{direction}' } },
  }),
  create(ProtocolTypeSchema, {
    id: 'modbus_tcp',
    ui: { label: 'Modbus TCP' },
    roles: [
      { id: 'server', label: 'Server' },
      { id: 'client', label: 'Client' },
    ],
    config: [
      { key: 'host', label: 'Host', kind: 'string', required: true, roles: ['client'] },
      { key: 'port', label: 'Port', kind: 'integer', required: true, default: '502', min: 1, max: 65535 },
      {
        key: 'interval',
        label: 'Poll/publish interval',
        kind: 'float',
        unit: 's',
        default: '1.0',
        min: 0.001,
      },
      {
        key: 'byte_order',
        label: 'Byte order',
        kind: 'enum',
        default: 'ABCD',
        options: [
          { value: 'ABCD', label: 'ABCD (big-endian)' },
          { value: 'CDAB', label: 'CDAB (word swap)' },
        ],
      },
    ],
    signals: { address: { template: '{space}:{offset}:{direction}:{dtype}:{scale}' } },
  }),
  create(ProtocolTypeSchema, {
    id: 'mqtt',
    ui: { label: 'MQTT' },
    roles: [
      { id: 'broker', label: 'Broker' },
      { id: 'client', label: 'Client' },
    ],
    config: [
      { key: 'host', label: 'Broker host', kind: 'string', required: true, roles: ['client'] },
      { key: 'port', label: 'Port', kind: 'integer', required: true, default: '1883', min: 1, max: 65535 },
      { key: 'password', label: 'Password', kind: 'string', secret: true, roles: ['client'] },
      { key: 'retain', label: 'Retain', kind: 'boolean', default: 'true', roles: ['client'] },
    ],
    signals: { address: { template: '{topic}:{dtype}:{direction}' } },
  }),
  create(ProtocolTypeSchema, {
    id: 'opcua',
    ui: { label: 'OPC-UA' },
    roles: [
      { id: 'server', label: 'Server' },
      { id: 'client', label: 'Client' },
    ],
    config: [
      { key: 'host', label: 'Host', kind: 'string', required: true, roles: ['client'] },
      { key: 'port', label: 'Port', kind: 'integer', required: true, default: '4840', min: 1, max: 65535 },
      { key: 'path', label: 'Endpoint path', kind: 'string', pattern: '^(/\\S*)?$' },
      {
        key: 'interval',
        label: 'Publish/poll interval',
        kind: 'float',
        unit: 's',
        default: '1.0',
        min: 0.001,
      },
    ],
    signals: { address: { template: '{node_id}:{dtype}:{direction}' } },
  }),
];

/** What a sample's configuration is read from; a library type's name is its type. */
interface Sample {
  name: string;
  type?: string;
  runtime?: NodeRuntime;
  category?: string;
}

/** The runner of a sample type, read from its name. */
function runnerOf(t: string): RunnerKind | undefined {
  if (t.includes('openplc')) return 'openplc';
  if (t.includes('plant')) return 'plant';
  if (t.includes('controller')) return 'controller';
  if (t.includes('proxy')) return 'proxy';
  if (t === 'dns' || t.includes('dns server')) return 'dns';
  if (t.includes('router') || t.includes('switch') || t.includes('firewall') || t.includes('gateway'))
    return 'network';
  return undefined;
}

/** The configuration of a sample node, from its type's name alone. */
export function sampleConfig(sample: Sample): NodeConfig {
  const type = (sample.type ?? sample.name).toLowerCase();
  const runtime = sample.runtime === 'vm' || sample.runtime === 'hardware' ? sample.runtime : 'container';
  const runner = runtime === 'container' ? runnerOf(type) : undefined;
  return {
    runtime,
    ...(runner ? { runner } : {}),
    url: '',
    gateway: '',
    resolver: '',
    draft: newDraft(runtime === 'vm' ? 'vm' : 'image'),
    seedFiles: [],
    usernsMode: '',
    allowNewPrivileges: false,
    securityOpt: [],
    openplc: { program: '', stepMs: null },
    plant: { model: 'script', file: '', stepMs: null },
    controller: { script: '', stepMs: null },
    proxy: { upstream: '', ports: [] },
    dns: [],
    network: {
      ...EMPTY_NETWORK,
      // The library type fixes what the device is: a switch bridges, a router routes, a firewall
      // also filters what it forwards.
      router: !type.includes('switch'),
      firewall: type.includes('firewall'),
    },
    hardware: { port: '', mode: 'macvlan' },
    inputs: [],
    outputs: [],
    protocols: [],
    providers: [],
  };
}

/** A sample node with its configuration, over a backend node that has only its kind. */
export function withConfig<T extends Sample>(sample: T): T & { config: NodeConfig; wire: Node } {
  const runtime =
    sample.runtime === 'vm' ? Runtime.VM : sample.runtime === 'hardware' ? Runtime.HARDWARE : Runtime.IMAGE;
  const wire = create(NodeSchema, { runtime, category: sample.category ?? '' });
  return { ...sample, config: sampleConfig(sample), wire };
}

/** A sample library type with its configuration, over a backend type that has only its kind. */
export function sampleType(type: Omit<LibraryType, 'config' | 'descriptor'>): LibraryType {
  const { config, wire } = withConfig(type);
  return { ...type, config, descriptor: create(NodeTypeSchema, { id: type.id, node: wire }) };
}
