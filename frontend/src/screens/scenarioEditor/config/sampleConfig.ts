import type { ProtocolInfo } from './configTypes';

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
