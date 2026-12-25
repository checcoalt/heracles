import { create } from '@bufbuild/protobuf';
import { ProtocolTypeSchema, type ProtocolType } from '../../../api/generated/heracles/v1/management_pb';
import {
  NodeSchema,
  Runtime,
  type Node,
  NodeTypeSchema,
} from '../../../api/generated/heracles/v1/topology_pb';
import type { LibraryType, NodeRuntime } from '../types';

/** A few protocols of the library, with the kinds of role and setting a descriptor can hold. */
export const SAMPLE_PROTOCOLS: readonly ProtocolType[] = [
  create(ProtocolTypeSchema, {
    id: 'canopen',
    label: 'CANopen',
    roles: [
      { id: 'slave', label: 'Slave' },
      { id: 'master', label: 'Master' },
    ],
    config: [
      { key: 'bus', label: 'CAN bus', kind: 'can_bus', required: true },
      { key: 'target', label: 'Target node', kind: 'bus_member', required: true, roles: ['master'] },
    ],
    addressFormat: 'sdo:{index}:{direction}',
  }),
  create(ProtocolTypeSchema, {
    id: 'modbus_tcp',
    label: 'Modbus TCP',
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
    addressFormat: '{space}:{offset}:{direction}:{dtype}:{scale}',
  }),
  create(ProtocolTypeSchema, {
    id: 'mqtt',
    label: 'MQTT',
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
    addressFormat: '{topic}:{dtype}:{direction}',
  }),
  create(ProtocolTypeSchema, {
    id: 'opcua',
    label: 'OPC-UA',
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
    addressFormat: '{node_id}:{dtype}:{direction}',
  }),
];

/** What a sample's configuration is read from; a library type's name is its type. */
interface Sample {
  name: string;
  type?: string;
  runtime?: NodeRuntime;
  category?: string;
}

/** The runtime of a sample container type, read from its name. */
function runtimeOf(t: string): Runtime {
  if (t.includes('openplc')) return Runtime.OPENPLC;
  if (t.includes('plant')) return Runtime.PLANT;
  if (t.includes('controller')) return Runtime.CONTROLLER;
  if (t.includes('proxy')) return Runtime.PROXY;
  if (t === 'dns' || t.includes('dns server')) return Runtime.DNS;
  if (/router|switch|firewall|gateway/.test(t)) return Runtime.NETWORK;
  return Runtime.IMAGE;
}

/** A sample node over a backend node that has only its kind, read from its type's name. */
export function withWire<T extends Sample>(sample: T): T & { wire: Node } {
  const type = (sample.type ?? sample.name).toLowerCase();
  const runtime =
    sample.runtime === 'vm' ? Runtime.VM : sample.runtime === 'hardware' ? Runtime.HARDWARE : runtimeOf(type);
  const wire = create(NodeSchema, {
    runtime,
    category: sample.category ?? '',
    // The library type fixes what the device is: a switch bridges, a router routes, a firewall
    // also filters what it forwards.
    ...(runtime === Runtime.NETWORK && {
      networkDevice: { router: !type.includes('switch'), firewall: type.includes('firewall') },
    }),
  });
  return { ...sample, wire };
}

/** A library type as the samples write it: built in unless it says otherwise. */
export type SampleType = Omit<LibraryType, 'descriptor' | 'custom'> & { custom?: boolean };

/** A sample library type, over a backend type that has only its kind. */
export function sampleType(type: SampleType): LibraryType {
  return {
    custom: false,
    ...type,
    descriptor: create(NodeTypeSchema, { id: type.id, node: withWire(type).wire }),
  };
}
