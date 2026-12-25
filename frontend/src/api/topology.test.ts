import { clone, create } from '@bufbuild/protobuf';
import { durationOf } from './duration';
import { describe, expect, it } from 'vitest';
import { configFromWire, configured } from './nodeConfig';
import { DEFAULT_ICON } from '../icons/namedIcon';
import { NodeTypeSchema } from './generated/heracles/v1/topology_pb';
import {
  AnchorSide,
  BusKind,
  BusSchema,
  NodeSchema,
  RadioRole,
  Runtime,
  SecurityMode,
  TopologySchema,
} from './generated/heracles/v1/topology_pb';
import { libraryFromWire, modelFromWire, modelToWire, withSignals } from './topology';
import { busFromType, nodeFromType } from '../screens/scenarioEditor/canvas/editorData';
import { copy, paste } from '../screens/scenarioEditor/canvas/clipboard';
import { removeNodes, setBusBitrate } from '../screens/scenarioEditor/canvas/links';
import { renameNode } from '../screens/scenarioEditor/canvas/rename';
import { busTaps } from '../screens/scenarioEditor/topology/wiring';

const icon = () => DEFAULT_ICON;

const PLC = create(NodeTypeSchema, {
  id: 'openplc',
  node: {
    runtime: Runtime.OPENPLC,
    category: 'control',
    ui: { label: 'OpenPLC', icon: 'Cpu' },
    interfaces: [{ name: 'eth0' }],
  },
});

const WIRE = create(TopologySchema, {
  types: [PLC],
  signals: [{ id: 'level' }],
  nodes: [
    {
      name: 'plc-1',
      type: 'openplc',
      configured: ['env', 'interfaces', 'protocols'],
      ui: { label: 'OpenPLC', icon: 'Cpu' },
      runtime: Runtime.OPENPLC,
      category: 'control',
      interfaces: [{ name: 'eth0', address: '10.0.0.2/24', mac: '02:00:00:00:00:02' }],
      env: ['MODE=demo'],
      protocols: [{}],
    },
    {
      name: 'ap-1',
      type: 'access-point',
      runtime: Runtime.NETWORK,
      interfaces: [
        { name: 'wlan0', radio: { role: RadioRole.AP, ssid: 'plant', frequencyMhz: 2437 } },
        { name: 'eth0' },
      ],
    },
  ],
  links: [
    {
      a: { node: 'plc-1', iface: 'eth0' },
      b: { node: 'ap-1', iface: 'eth0' },
      aToB: { delay: durationOf(0.4), lossPercent: 1 },
    },
  ],
  layout: {
    'plc-1': {
      x: 100,
      y: 200,
      interfaces: [
        { name: 'eth0', placement: 'top' },
        { name: 'can0', placement: 'bottom', bus: 'can-a' },
      ],
    },
    'ap-1': { x: 400, y: 200, interfaces: [{ name: 'eth0', placement: 'bottom' }] },
  },
  buses: [{ name: 'can-a', members: ['plc-1', 'ap-1'], can: { bitrate: 500000 } }],
  busLayout: { 'can-a': { x: 80, y: 420 } },
  annotations: [
    {
      shape: {
        case: 'zone',
        value: { id: 'z1', x: 0, y: 0, w: 600, h: 400, color: 'blue', label: 'Level 1' },
      },
    },
    {
      shape: {
        case: 'arrow',
        value: {
          id: 'f1',
          x1: 100,
          y1: 200,
          x2: 400,
          y2: 200,
          color: 'red',
          protocol: 'Modbus',
          startAnchor: { node: 'plc-1', side: AnchorSide.RIGHT },
          endAnchor: { node: 'ap-1', side: AnchorSide.LEFT },
          bend: { x: 260, y: 200 },
        },
      },
    },
    { shape: { case: 'basicShape', value: { id: 's1', x: 1, y: 1, w: 2, h: 2 } } },
    {
      shape: {
        case: 'text',
        value: { id: 'n1', x: 10, y: 10, w: 100, h: 40, color: 'chartreuse', text: 'Hello' },
      },
    },
  ],
});

describe('libraryFromWire', () => {
  it('names a type by its label and lists its interfaces', () => {
    expect(libraryFromWire([PLC], icon)).toEqual([
      expect.objectContaining({
        id: 'openplc',
        name: 'OpenPLC',
        category: 'control',
        custom: false,
        runtime: 'container',
        interfaces: [{ name: 'eth0', medium: 'ethernet' }],
      }),
    ]);
  });

  it('takes the category of a type of My nodes from its node, as the canvas does when it reads it back', () => {
    for (const category of ['network', '']) {
      const own = create(NodeTypeSchema, {
        id: 'vyos',
        custom: true,
        node: { runtime: Runtime.VM, category },
      });
      const [type] = libraryFromWire([own], icon);
      if (!type) throw new Error('no type');
      expect(type).toMatchObject({ category, custom: true });
      const placed = nodeFromType(type, 'r1', [0, 0]);
      const sent = modelToWire(
        { nodes: [placed], buses: [], links: [], drawings: [] },
        create(TopologySchema),
      );
      expect(placed.node.category).toBe(category);
      expect(modelFromWire(sent, icon).nodes[0]?.node.category).toBe(category);
    }
  });

  it('marks a bus type, which places a shared medium rather than a node', () => {
    const bus = create(NodeTypeSchema, { id: 'can-bus', node: { runtime: Runtime.BUS } });
    expect(libraryFromWire([bus], icon)[0]?.runtime).toBe('bus');
  });
});

describe('modelFromWire', () => {
  const model = modelFromWire(WIRE, icon);
  const plc = model.nodes.find((n) => n.node.name === 'plc-1');

  it('places nodes and their pins as the layout says, with the type name from the library', () => {
    expect(plc).toMatchObject({
      x: 100,
      y: 200,
      node: { type: 'OpenPLC', typeId: 'openplc', id: 'plc-1' },
    });
    expect(plc?.node.interfaces).toEqual([
      {
        name: 'eth0',
        medium: 'ethernet',
        edge: 'top',
        address: '10.0.0.2/24',
        mac: '02:00:00:00:00:02',
      },
      { name: 'can0', medium: 'can', edge: 'bottom', bus: 'can-a' },
    ]);
  });

  it('gives a bus member without a drawn pin one of its own', () => {
    const ap = model.nodes.find((n) => n.node.name === 'ap-1');
    expect(ap?.node.interfaces.find((i) => i.medium === 'can')).toEqual({
      name: 'can0',
      medium: 'can',
      edge: 'bottom',
      bus: 'can-a',
    });
    expect(model.buses[0]).toMatchObject({
      name: 'can-a',
      x: 80,
      y: 420,
      bitrate: 500_000,
    });
    expect(busTaps(model.nodes, 'can-a')).toEqual([
      { node: 'plc-1', iface: 'can0' },
      { node: 'ap-1', iface: 'can0' },
    ]);
  });

  it('reads links with their conditioning, and the drawings the canvas shows', () => {
    expect(model.links).toEqual([
      {
        a: { node: 'plc-1', iface: 'eth0' },
        b: { node: 'ap-1', iface: 'eth0' },
        aToB: { delayMs: 0.4, lossPercent: 1 },
      },
    ]);
    expect(model.drawings.map((d) => d.kind)).toEqual(['area', 'flow', 'note']);
    expect(model.drawings[1]).toMatchObject({
      from: { node: 'plc-1', side: 'right' },
      to: { node: 'ap-1', side: 'left' },
      mid: 260,
    });
    // A color this editor does not offer reads as neutral.
    expect(model.drawings[2]?.color).toBe('neutral');
  });

  it('avoids duplicate CAN names, ignores stale layout entries, and places buses cleanly for negative coords', () => {
    const wire = create(TopologySchema, {
      nodes: [
        { name: 'ecu-1', runtime: Runtime.IMAGE, interfaces: [{ name: 'can0' }] },
        { name: 'vm-1', runtime: Runtime.VM, interfaces: [{ name: 'eth0' }] },
      ],
      buses: [
        { name: 'bus-a', members: ['ecu-1'] },
        { name: 'bus-b', members: ['ecu-1'] },
      ],
      layout: {
        'ecu-1': {
          x: -500,
          y: -300,
          interfaces: [{ name: 'can1', placement: 'left', bus: 'bus-a' }],
        },
        'vm-1': {
          x: 0,
          y: 0,
          interfaces: [
            { name: 'eth0', placement: 'top' },
            { name: 'eth1', placement: 'left' },
            { name: '', placement: 'right' },
          ],
        },
      },
    });
    const m = modelFromWire(wire, icon);
    const ecu = m.nodes.find((n) => n.node.name === 'ecu-1')?.node;
    const names = ecu?.interfaces.map((i) => i.name) ?? [];
    expect(new Set(names).size).toBe(names.length);
    expect(names).toEqual(['can0', 'can1', 'can2']);
    const vm = m.nodes.find((n) => n.node.name === 'vm-1')?.node;
    expect(vm?.interfaces.map((i) => i.name)).toEqual(['eth0']);
    expect(m.buses[0]).toMatchObject({ x: -500, y: -140, width: 240 });
  });
});

describe('modelToWire', () => {
  it('gives back what was loaded when nothing changed, drawings the canvas cannot show included', () => {
    const model = modelFromWire(WIRE, icon);
    const back = modelToWire(model, WIRE);
    // A node saved before ids existed is written with its name as id, as the backend reads it.
    expect(back.nodes).toEqual(WIRE.nodes.map((n) => create(NodeSchema, { ...n, id: n.name })));
    expect(back.links).toEqual(WIRE.links);
    expect(back.signals).toEqual(WIRE.signals);
    expect(back.buses).toEqual(WIRE.buses);
    expect(back.annotations.map((a) => a.shape.case)).toEqual(['zone', 'arrow', 'text', 'basicShape']);
    expect(back.layout['plc-1']?.interfaces).toEqual(WIRE.layout['plc-1']?.interfaces);
    expect(modelFromWire(back, icon)).toEqual({
      ...model,
      nodes: model.nodes.map((p, i) => ({ ...p, node: { ...p.node, wire: back.nodes[i] } })),
    });
  });

  it('round-trips left and right pin placements through the wire layout', () => {
    const model = modelFromWire(WIRE, icon);
    const moved = {
      ...model,
      nodes: model.nodes.map((p) =>
        p.node.name === 'plc-1'
          ? {
              ...p,
              node: {
                ...p.node,
                interfaces: p.node.interfaces.map((i, idx) => ({
                  ...i,
                  edge: idx === 0 ? ('left' as const) : ('right' as const),
                })),
              },
            }
          : p,
      ),
    };
    const saved = modelToWire(moved, WIRE);
    expect(saved.layout['plc-1']?.interfaces.map((i) => i.placement)).toEqual(['left', 'right']);
    const reloaded = modelFromWire(saved, icon);
    const plcNode = reloaded.nodes.find((p) => p.node.name === 'plc-1')?.node;
    expect(plcNode?.interfaces.map((i) => i.edge)).toEqual(['left', 'right']);
  });

  it('keeps the saved order of bus members, and drops a deleted one', () => {
    const wire = clone(TopologySchema, WIRE);
    for (const b of wire.buses) b.members.reverse();
    const model = modelFromWire(wire, icon);
    expect(modelToWire(model, wire).buses[0]?.members).toEqual(['ap-1', 'plc-1']);
    expect(modelToWire(removeNodes(model, new Set(['ap-1'])), wire).buses[0]?.members).toEqual(['plc-1']);
  });

  it('saves a bus added from the library as a CAN bus with its layout, and no node', () => {
    const empty = create(TopologySchema);
    const model = modelFromWire(empty, icon);
    const added = { ...model, buses: [busFromType('can-bus-1', [120, 400])] };
    const saved = modelToWire(added, empty);
    expect(saved.nodes).toEqual([]);
    expect(saved.buses).toEqual([create(BusSchema, { name: 'can-bus-1', kind: BusKind.CAN, members: [] })]);
    expect(saved.busLayout['can-bus-1']).toMatchObject({ x: 120, y: 400 });
    // A bitrate chosen in the bus dialog reaches the wire.
    const rated = modelToWire(setBusBitrate(added, 'can-bus-1', 1_000_000), empty);
    expect(rated.buses[0]?.can?.bitrate).toBe(1_000_000);
  });

  it('saves a Wi-Fi node added from the library with the radio its type sets', () => {
    const AP = create(NodeTypeSchema, {
      id: 'access-point',
      node: {
        runtime: Runtime.IMAGE,
        interfaces: [
          {
            name: 'wlan0',
            radio: {
              role: RadioRole.AP,
              ssid: 'heracles-ap',
              frequencyMhz: 2437,
              security: { mode: SecurityMode.WPA2_PSK, passphrase: 'heracles-lab' },
            },
          },
        ],
      },
    });
    const [type] = libraryFromWire([AP], icon);
    if (!type) throw new Error('no type');
    const empty = create(TopologySchema);
    const model = modelFromWire(empty, icon);
    const added = { ...model, nodes: [nodeFromType(type, 'ap-1', [0, 0])] };
    const saved = modelToWire(added, empty);
    expect(saved.nodes[0]?.interfaces[0]?.radio).toEqual(AP.node?.interfaces[0]?.radio);
  });

  it('keeps what the type sets of an added node once its dialog is saved', () => {
    const web = create(NodeTypeSchema, {
      id: 'web',
      node: {
        runtime: Runtime.IMAGE,
        image: { source: { case: 'ref', value: 'nginx:1.29' } },
        controller: { script: 'pid.py' },
        env: ['MODE=demo'],
      },
    });
    const [type] = libraryFromWire([web], icon);
    if (!type) throw new Error('no type');
    const placed = nodeFromType(type, 'web-1', [0, 0]);
    const cfg = configFromWire(placed.node.wire);
    const node = {
      ...placed.node,
      name: 'front',
      wire: configured(placed.node.wire, { ...cfg, gateway: '10.0.0.1' }),
    };
    const empty = create(TopologySchema);
    const saved = modelToWire({ ...modelFromWire(empty, icon), nodes: [{ ...placed, node }] }, empty);
    expect(saved.nodes[0]).toMatchObject({
      name: 'front',
      gateway: '10.0.0.1',
      image: web.node?.image,
      controller: web.node?.controller,
      env: ['MODE=demo'],
    });
  });

  it('keeps the secrets of a renamed Wi-Fi interface and a renamed provider', () => {
    const enterprise = { radiusServerAddr: '10.0.0.5:1812', radiusSharedSecret: 'shared' };
    const wire = create(TopologySchema, {
      nodes: [
        {
          id: 'x',
          name: 'ap',
          runtime: Runtime.IMAGE,
          interfaces: [
            {
              name: 'wlan0',
              radio: { role: RadioRole.AP, security: { mode: SecurityMode.WPA2_ENTERPRISE, enterprise } },
            },
          ],
          actor: true,
          modelProviders: [{ name: 'openai', apiKey: 'k3y' }],
        },
      ],
    });
    const model = modelFromWire(wire, icon);
    const placed = model.nodes[0];
    if (!placed) throw new Error('no node');
    const cfg = configFromWire(placed.node.wire);
    const node = {
      ...placed.node,
      interfaces: placed.node.interfaces.map((i) => ({ ...i, name: 'wlan1' })),
      wire: configured(placed.node.wire, {
        ...cfg,
        providers: cfg.providers.map((p) => ({ ...p, name: 'main' })),
      }),
    };
    const back = modelToWire({ ...model, nodes: [{ ...placed, node }] }, wire);
    expect(back.nodes[0]?.interfaces[0]).toMatchObject({
      name: 'wlan1',
      radio: { security: { enterprise } },
    });
    expect(back.nodes[0]?.modelProviders[0]).toMatchObject({ name: 'main', apiKey: 'k3y' });
  });

  it('keeps a renamed node settings, and builds an added one from its library type', () => {
    const model = modelFromWire(WIRE, icon);
    const plc = model.nodes[0];
    if (!plc) throw new Error('no node');
    const renamed = { ...plc, node: { ...plc.node, name: 'plc-main' } };
    const added = {
      node: { ...plc.node, name: 'plc-2' },
      x: 0,
      y: 0,
    };
    const back = modelToWire({ ...model, nodes: [renamed, added], links: [], buses: [] }, WIRE);
    expect(back.nodes[0]).toMatchObject({ name: 'plc-main', env: ['MODE=demo'] });
    // From another scenario: its settings came with the paste; the type is its library type's.
    expect(back.nodes[1]).toMatchObject({
      name: 'plc-2',
      type: 'openplc',
      runtime: Runtime.OPENPLC,
      env: ['MODE=demo'],
    });
  });

  it('keeps each protocol its own hidden settings over a second save, once one is removed', () => {
    const wire = create(TopologySchema, {
      nodes: [
        {
          id: 'x',
          name: 'gw',
          protocols: ['modbus_tcp', 'mqtt', 'opcua'].map((protocol) => ({
            protocol,
            role: 'server',
            config: { password: `of-${protocol}` },
          })),
        },
      ],
    });
    const model = modelFromWire(wire, icon);
    const placed = model.nodes[0];
    if (!placed) throw new Error('no node');
    const cfg = configFromWire(placed.node.wire);
    const node = {
      ...placed.node,
      wire: configured(placed.node.wire, { ...cfg, protocols: cfg.protocols.slice(1) }),
    };
    const edited = { ...model, nodes: [{ ...placed, node }] };
    const first = modelToWire(edited, wire);
    const second = modelToWire(edited, first);
    for (const saved of [first, second])
      expect(saved.nodes[0]?.protocols.map((b) => [b.protocol, b.config.password])).toEqual([
        ['mqtt', 'of-mqtt'],
        ['opcua', 'of-opcua'],
      ]);
  });

  it('keeps every setting of a node pasted into another scenario', () => {
    const wire = create(TopologySchema, {
      nodes: [
        {
          id: 'x',
          name: 'gw',
          type: 'openplc',
          runtime: Runtime.IMAGE,
          protocols: [{ protocol: 'mqtt', role: 'client', config: { password: 'pw' } }],
        },
      ],
    });
    const clip = copy(modelFromWire(wire, icon), 'demo', ['gw'], []);
    const other = create(TopologySchema);
    const { content } = paste(modelFromWire(other, icon), clip, 0, 0);
    const saved = modelToWire({ ...modelFromWire(other, icon), nodes: [...content.nodes] }, other);
    expect(saved.nodes[0]).toMatchObject({
      name: 'gw-2',
      type: 'openplc',
      protocols: wire.nodes[0]?.protocols,
    });
    expect(saved.nodes[0]?.id).not.toBe('x');
  });

  it('rounds decimal rateBitsPerSec instead of throwing on BigInt conversion', () => {
    const model = modelFromWire(WIRE, icon);
    const withDecimal = {
      ...model,
      links: model.links.map((l) => ({ ...l, aToB: { ...l.aToB, rateBitsPerSec: 1234.6 } })),
    };
    const back = modelToWire(withDecimal, WIRE);
    expect(back.links[0]?.aToB?.rateBitsPerSec).toBe(1235n);
  });
});

describe('withSignals', () => {
  const model = modelFromWire(WIRE, icon);
  const read = new Map([
    [
      'plc-1',
      {
        list: [
          { name: 'LIT101', output: false },
          { name: 'MV101', output: true },
          { name: 'SPARE', output: false },
        ],
      },
    ],
    ['ap-1', { list: [{ name: 'LIT101', output: true }] }],
  ]);

  it('counts every signal and lists those another node declares the other way, with that peer', () => {
    const out = withSignals(model, read);
    expect(out.nodes[0]?.node.inputs).toEqual({ total: 2, signals: [{ name: 'LIT101', peer: 'ap-1' }] });
    expect(out.nodes[0]?.node.outputs).toEqual({ total: 1, signals: [] });
    expect(out.nodes[1]?.node.outputs).toEqual({ total: 1, signals: [{ name: 'LIT101', peer: 'plc-1' }] });
    expect(out.nodes[1]?.node.inputs).toBeUndefined();
  });

  it('follows the canvas as it is now: a renamed node, a deleted peer', () => {
    const renamed = withSignals(renameNode(model, 'plc-1', 'plc-9'), read);
    expect(renamed.nodes[1]?.node.outputs?.signals).toEqual([{ name: 'LIT101', peer: 'plc-9' }]);
    const alone = withSignals(removeNodes(model, new Set(['ap-1'])), read);
    expect(alone.nodes[0]?.node.inputs).toEqual({ total: 2, signals: [] });
  });

  it('marks a node whose code does not say with the reason, and leaves one nothing was read for', () => {
    const out = withSignals(model, new Map([['plc-1', { list: [], error: 'files/p.zip does not exist' }]]));
    expect(out.nodes[0]?.node.signalsError).toBe('files/p.zip does not exist');
    expect(out.nodes[0]?.node.inputs).toBeUndefined();
    expect(out.nodes[1]).toBe(model.nodes[1]);
    // Read again after the fix, over a node that still carries the mark.
    expect(withSignals(out, read).nodes[0]?.node.signalsError).toBeUndefined();
  });
});
