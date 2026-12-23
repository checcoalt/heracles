import { create } from '@bufbuild/protobuf';
import { NodeSchema, Runtime, type Node } from '../../../api/generated/heracles/v1/topology_pb';
import { newDraft } from '../../../features/nodeTypes/nodeTypeForm';
import type { NodeRuntime } from '../types';
import type { NodeConfig, ProtocolInfo, RunnerKind } from './configTypes';
import { EMPTY_NETWORK } from './nodeConfig';

/** The protocol library (protocols/*.yaml), until the backend lists it. */
export const SAMPLE_PROTOCOLS: readonly ProtocolInfo[] = [
  { id: 'canopen', label: 'CANopen', address: 'sdo:{index}:{direction}' },
  { id: 'dnp3', label: 'DNP3', address: '{group}:{index}:{direction}:{scale}' },
  { id: 'ethernet_ip', label: 'EtherNet/IP', address: '{tag}:{cip_type}:{direction}' },
  { id: 'goose', label: 'GOOSE', address: 'goose:{position}:{type}' },
  { id: 'goose_icd', label: 'GOOSE (ICD model)', address: 'goose_icd:{reference}' },
  { id: 'mms', label: 'IEC 61850 MMS', address: 'mms:{reference}:{fc}:{direction}' },
  { id: 'modbus_tcp', label: 'Modbus TCP', address: '{space}:{offset}:{direction}:{dtype}:{scale}' },
  { id: 'mqtt', label: 'MQTT', address: '{topic}:{dtype}:{direction}' },
  { id: 'opcua', label: 'OPC-UA', address: '{node_id}:{dtype}:{direction}' },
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

/** A sample node or library type with its configuration, over a backend node that has only its kind. */
export function withConfig<T extends Sample>(sample: T): T & { config: NodeConfig; wire: Node } {
  const runtime =
    sample.runtime === 'vm' ? Runtime.VM : sample.runtime === 'hardware' ? Runtime.HARDWARE : Runtime.IMAGE;
  const wire = create(NodeSchema, { runtime, category: sample.category ?? '' });
  return { ...sample, config: sampleConfig(sample), wire };
}
