import { clone, create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import {
  NodeLayoutSchema,
  NodeSchema,
  NodeTypeSchema,
  TopologySchema,
  type Topology,
} from './generated/heracles/v1/topology_pb';
import { mergeTopology } from './topologyMerge';
import { same } from './same';

const BASE = create(TopologySchema, {
  nodes: [
    { name: 'plc-1', runtime: 'openplc', env: ['A=1'], interfaces: [{ name: 'eth0' }] },
    { name: 'hmi-1', runtime: 'image', interfaces: [{ name: 'eth0' }] },
  ],
  links: [{ a: { node: 'plc-1', iface: 'eth0' }, b: { node: 'hmi-1', iface: 'eth0' } }],
  layout: { 'plc-1': { x: 0, y: 0 }, 'hmi-1': { x: 300, y: 0 } },
  annotations: [
    {
      shape: {
        case: 'arrow',
        value: { id: 'f1', protocol: 'Modbus', startAnchor: { node: 'plc-1', side: 'right' } },
      },
    },
  ],
});

/** A copy of the base changed by `edit`. */
function edited(edit: (t: Topology) => void): Topology {
  const t = clone(TopologySchema, BASE);
  edit(t);
  return t;
}

/** The node of a topology by name. */
function node(t: Topology, name: string) {
  return t.nodes.find((n) => n.name === name);
}

describe('mergeTopology', () => {
  it('keeps changes made to different nodes on each side', () => {
    const mine = edited((t) => {
      (t.layout['plc-1'] ?? { x: 0 }).x = 40;
    });
    const theirs = edited((t) => {
      (t.layout['hmi-1'] ?? { y: 0 }).y = 90;
    });
    const merged = mergeTopology(BASE, mine, theirs);
    expect(merged.layout['plc-1']?.x).toBe(40);
    expect(merged.layout['hmi-1']?.y).toBe(90);
  });

  it('keeps changes to different fields of the same node, and takes mine on the same field', () => {
    const mine = edited((t) => {
      const n = node(t, 'plc-1');
      if (n) n.env = ['A=2'];
    });
    const theirs = edited((t) => {
      const n = node(t, 'plc-1');
      if (n) {
        n.cmd = ['run'];
        n.env = ['A=3'];
      }
    });
    const n = node(mergeTopology(BASE, mine, theirs), 'plc-1');
    expect(n?.cmd).toEqual(['run']);
    expect(n?.env).toEqual(['A=2']);
  });

  it('keeps a node one side changed while the other deleted it', () => {
    const mine = edited((t) => {
      t.nodes = t.nodes.filter((n) => n.name !== 'hmi-1');
      t.links = [];
    });
    const theirs = edited((t) => {
      const n = node(t, 'hmi-1');
      if (n) n.env = ['KIOSK=1'];
    });
    const merged = mergeTopology(BASE, mine, theirs);
    expect(node(merged, 'hmi-1')?.env).toEqual(['KIOSK=1']);
    // The link was only deleted, not changed, by the side that deleted it: it goes.
    expect(merged.links).toEqual([]);
  });

  it('deletes what one side deleted and the other left alone, with the links to it', () => {
    const mine = edited((t) => {
      t.nodes = t.nodes.filter((n) => n.name !== 'hmi-1');
      delete t.layout['hmi-1'];
    });
    const merged = mergeTopology(
      BASE,
      mine,
      edited(() => undefined),
    );
    expect(merged.nodes.map((n) => n.name)).toEqual(['plc-1']);
    expect(merged.links).toEqual([]);
    expect(Object.keys(merged.layout)).toEqual(['plc-1']);
  });

  it('follows a rename on one side into the other side edits and references', () => {
    // Nodes saved with ids: a rename keeps the id.
    const withIds = edited((t) => {
      t.nodes.forEach((n) => Object.assign(n, { id: n.name }));
    });
    const mine = edited((t) => {
      t.nodes.forEach((n) => Object.assign(n, { id: n.name }));
      const n = node(t, 'plc-1');
      if (n) n.name = 'plc-main';
      t.layout['plc-main'] = t.layout['plc-1'] ?? create(NodeLayoutSchema);
      delete t.layout['plc-1'];
      if (t.links[0]?.a) t.links[0].a.node = 'plc-main';
      const f = t.annotations[0]?.shape;
      if (f?.case === 'arrow' && f.value.startAnchor) f.value.startAnchor.node = 'plc-main';
    });
    const theirs = edited((t) => {
      t.nodes.forEach((n) => Object.assign(n, { id: n.name }));
      const n = node(t, 'plc-1');
      if (n) n.env = ['A=9'];
      (t.layout['plc-1'] ?? { y: 0 }).y = 70;
    });
    const merged = mergeTopology(withIds, mine, theirs);
    expect(node(merged, 'plc-main')?.env).toEqual(['A=9']);
    expect(node(merged, 'plc-1')).toBeUndefined();
    expect(merged.layout['plc-main']?.y).toBe(70);
    expect(merged.links[0]?.a?.node).toBe('plc-main');
    const f = merged.annotations[0]?.shape;
    expect(f?.case === 'arrow' && f.value.startAnchor?.node).toBe('plc-main');
  });

  it('leaves the versions it merges as they were', () => {
    const base = edited((t) => {
      for (const n of t.nodes) n.id = `id-${n.name}`;
    });
    const mine = clone(TopologySchema, base);
    // The node the arrow starts from is gone in theirs.
    const theirs = clone(TopologySchema, base);
    theirs.nodes = theirs.nodes.filter((n) => n.name !== 'plc-1');
    mergeTopology(base, mine, theirs);
    expect(mine.annotations).toEqual(BASE.annotations);
    expect(theirs.annotations).toEqual(BASE.annotations);
  });

  it('keeps what each side added', () => {
    const mine = edited((t) => {
      t.nodes.push(create(NodeSchema, { name: 'ids-1' }));
    });
    const theirs = edited((t) => {
      t.signals.push({ $typeName: 'heracles.v1.Signal', id: 'LIT101' });
    });
    const merged = mergeTopology(BASE, mine, theirs);
    expect(merged.nodes.map((n) => n.name)).toEqual(['plc-1', 'hmi-1', 'ids-1']);
    expect(merged.signals.map((s) => s.id)).toEqual(['LIT101']);
  });

  it('gives back theirs when mine did not change anything', () => {
    const theirs = edited((t) => {
      (t.layout['hmi-1'] ?? { x: 0 }).x = 1;
    });
    expect(same(mergeTopology(BASE, clone(TopologySchema, BASE), theirs), theirs)).toBe(true);
  });

  it('keeps the values of a node added over another version of its type, as its own', () => {
    const adding = (name: string, log: string) =>
      edited((t) => {
        t.types.push(create(NodeTypeSchema, { id: 'box', node: { env: [log] } }));
        t.nodes.push(create(NodeSchema, { name, type: 'box', env: [log] }));
      });
    const merged = mergeTopology(BASE, adding('mine', 'LOG=2'), adding('theirs', 'LOG=1'));
    expect(merged.types.map((x) => x.node?.env)).toEqual([['LOG=1']]);
    expect(node(merged, 'theirs')?.configured).toEqual([]);
    expect(node(merged, 'mine')).toMatchObject({ env: ['LOG=2'], configured: ['env'] });
  });

  it('merges concurrent pin placement edits on different interfaces of the same node', () => {
    const base = edited((t) => {
      t.layout['plc-1'] = create(NodeLayoutSchema, {
        x: 0,
        y: 0,
        interfaces: [
          { name: 'eth0', placement: 'top' },
          { name: 'eth1', placement: 'top' },
        ],
      });
    });
    const mine = clone(TopologySchema, base);
    const mineEth0 = mine.layout['plc-1']?.interfaces[0];
    if (mineEth0) mineEth0.placement = 'left';
    const theirs = clone(TopologySchema, base);
    const theirsEth1 = theirs.layout['plc-1']?.interfaces[1];
    if (theirsEth1) theirsEth1.placement = 'right';

    const merged = mergeTopology(base, mine, theirs);
    expect(merged.layout['plc-1']?.interfaces.map((i) => [i.name, i.placement])).toEqual([
      ['eth0', 'left'],
      ['eth1', 'right'],
    ]);
  });
});

describe('same', () => {
  it('reads an unset field as equal to its zero value only where protobuf does', () => {
    expect(same({ a: 1n }, { a: 1n })).toBe(true);
    expect(same(new Uint8Array([1]), new Uint8Array([1]))).toBe(true);
    expect(same([1, 2], [2, 1])).toBe(false);
  });
});
