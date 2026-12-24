import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { DEFAULT_ICON } from '../icons/namedIcon';
import { copy, paste } from '../screens/scenarioEditor/canvas/clipboard';
import { removeBus, removeNodes, renameBus } from '../screens/scenarioEditor/canvas/links';
import { renameNode, saveNodeData } from '../screens/scenarioEditor/canvas/rename';
import { NodeSchema, TopologySchema, type Topology } from './generated/heracles/v1/topology_pb';
import { modelFromWire } from './topology';
import { mergeTopology } from './topologyMerge';

/** A dns node, a CAN pair, and a node that names each of them. */
const base = (): Topology =>
  create(TopologySchema, {
    revision: 'r1',
    nodes: [
      { id: '1', name: 'ns', dns: { records: { self: 'ns.eth1', 'ecu.lan': 'ecu.eth1', web: '10.0.0.9' } } },
      { id: '2', name: 'ecu', resolver: 'ns' },
      {
        id: '3',
        name: 'plc',
        resolver: 'ns.eth1',
        protocols: [
          { protocol: 'canopen', role: 'master', config: { bus: 'can-a', target: 'ecu' } },
          { protocol: 'mqtt', role: 'client', config: { target: 'ecu' } },
        ],
      },
    ],
    buses: [{ name: 'can-a', members: ['ecu', 'plc'] }],
  });
const model = () => modelFromWire(base(), () => DEFAULT_ICON);
const wires = (m: { nodes: ReturnType<typeof model>['nodes'] }) => m.nodes.map((n) => n.node.wire);

describe('the settings that name a node', () => {
  it('follow its rename, and become the own settings of the nodes that hold them', () => {
    const [ns, ecu, plc] = wires(renameNode(renameNode(model(), 'ns', 'dns.main'), 'ecu', 'ecu-9'));
    expect(ns?.dns?.records).toEqual({ self: 'dns.main.eth1', 'ecu.lan': 'ecu-9.eth1', web: '10.0.0.9' });
    expect(ecu).toMatchObject({ resolver: 'dns.main', configured: ['resolver'] });
    expect(plc).toMatchObject({ resolver: 'dns.main.eth1', configured: ['protocols', 'resolver'] });
    expect(plc?.protocols.map((p) => p.config)).toEqual([
      { bus: 'can-a', target: 'ecu-9' },
      // Only CANopen names a node in its settings.
      { target: 'ecu' },
    ]);
  });

  it('follow a rename made in the dialog of the node itself', () => {
    const m = model();
    const ns = m.nodes[0]?.node;
    if (!ns) throw new Error('no node');
    const saved = saveNodeData(m, 'ns', { ...ns, name: 'dns' });
    expect(saved.nodes[0]?.node.name).toBe('dns');
    expect(wires(saved)[0]?.dns?.records.self).toBe('dns.eth1');
  });

  it('go with it', () => {
    const [ns, plc] = wires(removeNodes(model(), new Set(['ecu'])));
    expect(Object.keys(ns?.dns?.records ?? {})).toEqual(['self', 'web']);
    expect(plc?.protocols[0]?.config).toEqual({ bus: 'can-a' });
    expect(wires(removeNodes(model(), new Set(['ns']))).map((n) => n.resolver)).toEqual(['', '']);
  });

  it('leave a node whose name starts with it and a dot alone', () => {
    const t = create(TopologySchema, {
      nodes: [
        { id: '1', name: 'ns' },
        { id: '2', name: 'ns.backup' },
        { id: '3', name: 'pc', resolver: 'ns.backup' },
      ],
    });
    const m = modelFromWire(t, () => DEFAULT_ICON);
    expect(wires(renameNode(m, 'ns', 'main'))[2]?.resolver).toBe('ns.backup');
    expect(wires(removeNodes(m, new Set(['ns'])))[1]?.resolver).toBe('ns.backup');
  });

  it('do not name, in a paste elsewhere, what is not there', () => {
    const empty = modelFromWire(create(TopologySchema), () => DEFAULT_ICON);
    const { content } = paste(empty, copy(model(), 's', ['plc'], []), 0, 0);
    expect(wires(content)[0]?.resolver).toBe('');
    expect(wires(content)[0]?.protocols[0]?.config).toEqual({});
  });

  it('name the copies pasted with it', () => {
    const m = model();
    const { content } = paste(m, copy(m, 's', ['ns', 'ecu'], []), 0, 0);
    expect(wires(content)[4]?.resolver).toBe('ns-2');
    expect(wires(content)[1]?.resolver).toBe('ns');
  });

  it('follow a rename made elsewhere, in a merge', () => {
    const renamed = base();
    const [ns, ecu, plc] = renamed.nodes;
    if (!ns?.dns || !ecu || !plc) throw new Error('no nodes');
    ns.name = 'dns';
    ns.dns.records.self = 'dns.eth1';
    ecu.resolver = 'dns';
    plc.resolver = 'dns.eth1';
    const mine = base();
    mine.nodes.push(create(NodeSchema, { id: '4', name: 'hmi', resolver: 'ns' }));
    const out = mergeTopology(base(), mine, renamed);
    expect(out.nodes.map((n) => [n.name, n.resolver])).toEqual([
      ['dns', ''],
      ['ecu', 'dns'],
      ['plc', 'dns.eth1'],
      ['hmi', 'dns'],
    ]);
  });
});

describe('the settings that name a bus', () => {
  it('follow its rename and go with it', () => {
    const bus = (m: ReturnType<typeof model>) => wires(m)[2]?.protocols[0]?.config.bus;
    expect(bus(renameBus(model(), 'can-a', 'can-b'))).toBe('can-b');
    expect(bus(removeBus(model(), 'can-a'))).toBeUndefined();
  });
});

describe('a pasted interface', () => {
  it('has no hardware address of its own, so no two share one', () => {
    const m = modelFromWire(
      create(TopologySchema, {
        nodes: [{ id: '1', name: 'a', interfaces: [{ name: 'eth1', mac: '02:00:00:00:00:01' }] }],
      }),
      () => DEFAULT_ICON,
    );
    const { content } = paste(m, copy(m, 's', ['a'], []), 0, 0);
    expect(content.nodes.map((n) => n.node.interfaces[0]?.mac)).toEqual(['02:00:00:00:00:01', undefined]);
  });
});
