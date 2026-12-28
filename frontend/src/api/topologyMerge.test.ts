import { clone, create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import {
  BusSchema,
  InterfaceSchema,
  LinkSchema,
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

  describe('the members of a bus', () => {
    const can = (node: string, iface = 'can0') => ({ node, iface });
    /** The base with ids, a CAN interface on each node and a bus on both, changed by `change`. */
    const at = (change: (t: Topology) => void) =>
      edited((t) => {
        for (const name of ['io-1', 'rtu-1']) t.nodes.push(create(NodeSchema, { name }));
        for (const n of t.nodes) {
          n.id = n.name;
          n.interfaces.push(create(InterfaceSchema, { name: 'can0', can: true }));
        }
        t.buses = [create(BusSchema, { name: 'can-a', members: [can('plc-1'), can('hmi-1')] })];
        change(t);
      });
    const members = (mine: (t: Topology) => void, theirs: (t: Topology) => void) =>
      mergeTopology(
        at(() => undefined),
        at(mine),
        at(theirs),
      ).buses[0]?.members.map((m) => `${m.node} ${m.iface}`);
    const put = (t: Topology, ...list: ReturnType<typeof can>[]) => {
      t.buses = [create(BusSchema, { name: 'can-a', members: list })];
    };

    it('follow a rename, and go with a node that is gone', () => {
      const rename = (t: Topology) => {
        const n = node(t, 'plc-1');
        if (n) n.name = 'plc-main';
        put(t, can('plc-main'), can('hmi-1'));
      };
      const drop = (t: Topology) => {
        t.nodes = t.nodes.filter((n) => n.name !== 'hmi-1');
        t.links = [];
        put(t, can('plc-1'));
      };
      expect(members(rename, drop)).toEqual(['plc-main can0']);
    });

    it('keep what each side adds and takes off', () => {
      expect(
        members(
          (t) => {
            put(t, can('plc-1'), can('hmi-1'), can('io-1'));
          },
          (t) => {
            put(t, can('plc-1'), can('rtu-1'));
          },
        ),
      ).toEqual(['plc-1 can0', 'io-1 can0', 'rtu-1 can0']);
    });

    it('go with an interface that the other side removed', () => {
      const unplug = (t: Topology) => {
        const n = node(t, 'hmi-1');
        if (n) n.interfaces = n.interfaces.filter((i) => !i.can);
        put(t, can('plc-1'));
      };
      const add = (t: Topology) => {
        put(t, can('plc-1'), can('hmi-1'), can('io-1'));
      };
      expect(members(add, unplug)).toEqual(['plc-1 can0', 'io-1 can0']);
      // Free on their side before, joined on mine meanwhile.
      const free = (t: Topology) => {
        const n = node(t, 'io-1');
        if (n) n.interfaces = [];
      };
      expect(members(add, free)).toEqual(['plc-1 can0', 'hmi-1 can0']);
    });

    it('keep the one each side adds on the same node, each with its interface', () => {
      const join = (iface: string, bus: string) => (t: Topology) => {
        node(t, 'io-1')?.interfaces.push(create(InterfaceSchema, { name: iface, can: true }));
        t.buses.push(create(BusSchema, { name: bus, members: [can('io-1', iface), can('plc-1')] }));
      };
      const merged = mergeTopology(
        at(() => undefined),
        at(join('can1', 'can-b')),
        at(join('can2', 'can-c')),
      );
      expect(node(merged, 'io-1')?.interfaces.map((i) => i.name)).toEqual(['can0', 'can2', 'can1']);
      expect(merged.buses.map((b) => [b.name, b.members[0]?.iface])).toEqual([
        ['can-a', 'can0'],
        ['can-b', 'can1'],
        ['can-c', 'can2'],
      ]);
    });

    it('stay whole on a bus one side deleted and the other changed', () => {
      const remove = (t: Topology) => {
        t.buses = [];
      };
      const rate = (t: Topology) => {
        if (t.buses[0]) t.buses[0].bitrate = 125_000;
      };
      expect(members(remove, rate)).toEqual(['plc-1 can0', 'hmi-1 can0']);
    });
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
      t.nodes.push(create(NodeSchema, { name: 'ap-1' }));
    });
    const merged = mergeTopology(BASE, mine, theirs);
    expect(merged.nodes.map((n) => n.name)).toEqual(['plc-1', 'hmi-1', 'ids-1', 'ap-1']);
  });

  it('merges the interfaces of a node one by one, and marks them as its own', () => {
    const mine = edited((t) => {
      const n = node(t, 'plc-1');
      if (n?.interfaces[0]) n.interfaces[0].mac = '02:00:00:00:00:01';
      n?.interfaces.push(create(InterfaceSchema, { name: 'eth1' }));
      if (n) n.configured = ['interfaces'];
    });
    const theirs = edited((t) => {
      const n = node(t, 'plc-1');
      if (n?.interfaces[0]) n.interfaces[0].address = '10.0.0.1/24';
      n?.interfaces.push(create(InterfaceSchema, { name: 'eth2' }));
      if (n) n.configured = ['interfaces'];
    });
    const plc = node(mergeTopology(BASE, mine, theirs), 'plc-1');
    expect(plc?.interfaces).toEqual([
      create(InterfaceSchema, { name: 'eth0', mac: '02:00:00:00:00:01', address: '10.0.0.1/24' }),
      create(InterfaceSchema, { name: 'eth2' }),
      create(InterfaceSchema, { name: 'eth1' }),
    ]);
    expect(plc?.configured).toEqual(['interfaces']);
  });

  it('keeps an interface one, renamed on one side and changed on the other', () => {
    const at = (change: (t: Topology) => void) =>
      edited((t) => {
        node(t, 'plc-1')?.interfaces.push(create(InterfaceSchema, { name: 'eth1' }));
        change(t);
      });
    const second = (t: Topology) => node(t, 'plc-1')?.interfaces[1];
    const merged = mergeTopology(
      at(() => undefined),
      at((t) => {
        Object.assign(second(t) ?? {}, { name: 'lan' });
      }),
      at((t) => {
        Object.assign(second(t) ?? {}, { address: '10.0.0.1/24' });
      }),
    );
    expect(node(merged, 'plc-1')?.interfaces.slice(1)).toEqual([
      create(InterfaceSchema, { name: 'lan', address: '10.0.0.1/24' }),
    ]);
  });

  describe('an interface renamed on one side', () => {
    const at = (change: (t: Topology) => void) =>
      edited((t) => {
        for (const n of t.nodes) {
          n.id = n.name;
          n.interfaces.push(create(InterfaceSchema, { name: 'p1', can: true }));
        }
        change(t);
      });
    const rename = (to: string) => (t: Topology) => {
      Object.assign(node(t, 'plc-1')?.interfaces[1] ?? {}, { name: to });
    };
    const ends = ['plc-1', 'hmi-1'].map((n) => ({ node: n, iface: 'p1' }));
    const link = (t: Topology) => {
      const [a, b] = ends;
      t.links.push(create(LinkSchema, { ...(a && { a }), ...(b && { b }) }));
    };
    const join = (t: Topology) => {
      t.buses.push(create(BusSchema, { name: 'can-a', members: ends }));
    };
    const base = at(() => undefined);

    it('keeps the link and the bus membership the other side gives it', () => {
      for (const [mine, theirs] of [
        [rename('lan'), link],
        [link, rename('lan')],
      ] as const) {
        const merged = mergeTopology(base, at(mine), at(theirs));
        expect(merged.links.map((l) => `${l.a?.node ?? ''} ${l.a?.iface ?? ''}`)).toEqual([
          'plc-1 eth0',
          'plc-1 lan',
        ]);
      }
      const merged = mergeTopology(base, at(rename('lan')), at(join));
      expect(merged.buses[0]?.members.map((m) => `${m.node} ${m.iface}`)).toEqual(['plc-1 lan', 'hmi-1 p1']);
    });

    it('keeps its name when the other side gave the new one to another', () => {
      const add = (t: Topology) => {
        node(t, 'plc-1')?.interfaces.push(create(InterfaceSchema, { name: 'lan', mac: '02:00:00:00:00:09' }));
      };
      const names = (mine: (t: Topology) => void, theirs: (t: Topology) => void) =>
        node(mergeTopology(base, at(mine), at(theirs)), 'plc-1')?.interfaces.map((i) => i.name);
      expect(names(rename('lan'), add)).toEqual(['eth0', 'p1', 'lan']);
      expect(names(add, rename('lan'))).toEqual(['eth0', 'p1', 'lan']);
    });
  });

  it('drops a link to an interface the other side took away', () => {
    const at = (change: (t: Topology) => void) =>
      edited((t) => {
        for (const n of t.nodes) n.interfaces.push(create(InterfaceSchema, { name: 'eth1' }));
        change(t);
      });
    const merged = mergeTopology(
      at(() => undefined),
      at((t) => {
        const [a, b] = ['plc-1', 'hmi-1'].map((n) => ({ node: n, iface: 'eth1' }));
        t.links.push(create(LinkSchema, { ...(a && { a }), ...(b && { b }) }));
      }),
      at((t) => {
        node(t, 'hmi-1')?.interfaces.pop();
      }),
    );
    expect(merged.links.map((l) => l.a?.iface)).toEqual(['eth0']);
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
