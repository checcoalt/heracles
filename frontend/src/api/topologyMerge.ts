import { clone, create, type DescMessage, type Message } from '@bufbuild/protobuf';
import {
  AnnotationSchema,
  BusLayoutSchema,
  BusSchema,
  EndpointSchema,
  InterfaceLayoutSchema,
  InterfaceSchema,
  LinkSchema,
  NodeLayoutSchema,
  NodeSchema,
  TopologySchema,
  type Annotation,
  type Bus,
  type BusLayout,
  type Endpoint,
  type Interface,
  type Link,
  type Node,
  type NodeLayout,
  type Topology,
} from './generated/heracles/v1/topology_pb';
import { mergeConfigured, overType } from './configured';
import { mapReferences, renamedInterfaces } from './references';
import { same } from './same';

/*
 * Three-way merge of a scenario's topology: the version both sides started from (base), this
 * client's (mine) and the latest saved by someone else (theirs). Elements are matched by identity:
 * nodes by id, links by their two ends, buses by name, drawings by id. A change made
 * on one side only is kept; a field changed on both sides takes mine, since this client saves last;
 * an element deleted on one side and changed on the other is kept, so no edit is lost to a delete.
 *
 * Names are what links, buses, the layout, drawing anchors and some settings of a node reference, and a node can be renamed
 * on either side. So each version is first rewritten with node ids in place of names, merged, and
 * written back with the merged nodes' names.
 */

/**
 * Merges one message field by field: each field, or oneof as a whole, takes the side that changed
 * it, and mine when both did.
 */
function mergeFields(schema: DescMessage, base: Message, mine: Message, theirs: Message): Message {
  const out = create(schema) as unknown as Record<string, unknown>;
  for (const member of schema.members) {
    const k = member.localName;
    const b = (base as unknown as Record<string, unknown>)[k];
    const m = (mine as unknown as Record<string, unknown>)[k];
    const t = (theirs as unknown as Record<string, unknown>)[k];
    out[k] = same(m, b) ? t : m;
  }
  if (schema === NodeSchema) {
    const [b, m, t] = [base as Node, mine as Node, theirs as Node];
    const node = mergeConfigured(out as unknown as Node, b, m, t);
    node.interfaces = mergeInterfaceLists(b.interfaces, m.interfaces, t.interfaces, (name, ...sides) => {
      const one = mergeOne(InterfaceSchema, ...sides) as Interface | undefined;
      return one && create(InterfaceSchema, { ...one, name });
    });
    return node;
  }
  return out as unknown as Message;
}

type Named = readonly { name: string }[];

/** The name each interface of `side` had in `base`, which identifies it: its own for a new one. */
function identities(base: Named, side: Named): Map<string, string> {
  const was = new Map([...renamedInterfaces(base, side)].map(([from, to]) => [to, from]));
  return new Map(side.map(({ name }) => [name, was.get(name) ?? name]));
}

/**
 * The name of each interface after a merge, by identity: the new one of the side that renamed it, mine
 * when both did, unless another interface has that name.
 */
function mergedNames(base: Named, mine: Named, theirs: Named): Map<string, string> {
  const [m, t] = [mine, theirs].map(
    (side) => new Map([...identities(base, side)].map(([name, id]) => [id, name])),
  );
  const ids = new Set([...(t?.keys() ?? []), ...(m?.keys() ?? [])]);
  const names = new Map<string, string>();
  for (const id of ids) {
    const renamed = [m?.get(id), t?.get(id)].find((n) => n !== undefined && n !== id);
    const taken = renamed !== undefined && (ids.has(renamed) || [...names.values()].includes(renamed));
    names.set(id, taken ? id : (renamed ?? id));
  }
  return names;
}

/**
 * The interfaces of a node both sides may have changed, merged one by one with `merge`, which gets the
 * name of the result; a renamed one is still the same. A link drawn on either side can add one. Theirs
 * come first, in their order, which is that of a vm's network cards.
 */
export function mergeInterfaceLists<T extends { name: string }>(
  base: readonly T[],
  mine: readonly T[],
  theirs: readonly T[],
  merge: (name: string, base?: T, mine?: T, theirs?: T) => T | undefined,
): T[] {
  if (same(mine, base)) return [...theirs];
  if (same(theirs, base)) return [...mine];
  const byId = (side: readonly T[]) => {
    const ids = identities(base, side);
    return new Map(side.map((i) => [ids.get(i.name), i]));
  };
  const [b, m, t] = [byId(base), byId(mine), byId(theirs)];
  return [...mergedNames(base, mine, theirs)].flatMap(
    ([id, name]) => merge(name, b.get(id), m.get(id), t.get(id)) ?? [],
  );
}

/** One element on three sides: undefined where the side does not have it. */
function mergeOne(schema: DescMessage, b?: Message, m?: Message, t?: Message): Message | undefined {
  if (!m && !t) return undefined;
  if (!b) return m && t ? mergeFields(schema, create(schema), m, t) : (m ?? t);
  // Deleted on one side: gone if the other left it alone, kept with the other's change otherwise.
  if (!m) return t && same(t, b) ? undefined : t;
  if (!t) return same(m, b) ? undefined : m;
  if (same(m, b)) return t;
  if (same(t, b)) return m;
  return mergeFields(schema, b, m, t);
}

/** One node merged from its version both sides started from, with every change of either. */
export function mergeNode(base: Node, mine: Node, theirs: Node): Node {
  return mergeOne(NodeSchema, base, mine, theirs) as Node;
}

/** Merges one node's layout, combining per-interface pin placements by interface name. */
function mergeNodeLayout(b?: NodeLayout, m?: NodeLayout, t?: NodeLayout): NodeLayout | undefined {
  const merged = mergeOne(NodeLayoutSchema, b, m, t) as NodeLayout | undefined;
  if (!merged || !b || !m || !t) return merged;
  if (same(m.interfaces, b.interfaces) || same(t.interfaces, b.interfaces)) return merged;
  const byName = (l: NodeLayout) => new Map(l.interfaces.map((i) => [i.name, i]));
  const interfaces = [...mergeKeyed(InterfaceLayoutSchema, byName(b), byName(m), byName(t)).values()];
  return create(NodeLayoutSchema, { ...merged, interfaces });
}

/** The members of `merged`, a bus both sides may have changed, combined by node. */
function mergeMembers(merged: Bus, b?: Bus, m?: Bus, t?: Bus): Endpoint[] {
  if (!m || !t) return merged.members;
  const byNode = (bus?: Bus) => new Map(bus?.members.map((e) => [e.node, e]));
  return [...mergeKeyed(EndpointSchema, byNode(b), byNode(m), byNode(t)).values()];
}

/** Merges three keyed collections; the result keeps mine's order, then what only theirs added. */
function mergeKeyed<T extends Message>(
  schema: DescMessage,
  base: ReadonlyMap<string, T>,
  mine: ReadonlyMap<string, T>,
  theirs: ReadonlyMap<string, T>,
): Map<string, T> {
  const keys = [...mine.keys(), ...[...theirs.keys()].filter((k) => !mine.has(k))];
  // Keys only base has were deleted on both sides.
  const out = new Map<string, T>();
  for (const k of keys) {
    const merged = mergeOne(schema, base.get(k), mine.get(k), theirs.get(k));
    if (merged) out.set(k, merged as T);
  }
  return out;
}

/** A node's identity: its id, or its name for one written by hand without it. */
export function nodeId(n: Node): string {
  return n.id === '' ? n.name : n.id;
}

/** A version of the topology with node ids in place of names, every collection keyed. */
interface Normal {
  nodes: Map<string, Node>;
  links: Map<string, Link>;
  layout: Map<string, NodeLayout>;
  buses: Map<string, Bus>;
  busLayout: Map<string, BusLayout>;
  annotations: Map<string, Annotation>;
}

/** The annotation's id, whatever its kind. */
function annotationId(a: Annotation): string {
  return a.shape.value?.id ?? '';
}

/** A link's key: its two ends by node id, in a fixed order so a reversed link matches. */
function linkKey(l: Link): string {
  const ends = [`${l.a?.node ?? ''}.${l.a?.iface ?? ''}`, `${l.b?.node ?? ''}.${l.b?.iface ?? ''}`].sort();
  return ends.join('|');
}

/** The annotation with its node anchors renamed; `a` itself is left as it is. */
function withAnchors(a: Annotation, rename: (n: string) => string): Annotation {
  if (a.shape.case !== 'arrow') return a;
  const out = clone(AnnotationSchema, a);
  if (out.shape.case !== 'arrow') return out;
  const v = out.shape.value;
  if (v.startAnchor) v.startAnchor = { ...v.startAnchor, node: rename(v.startAnchor.node) };
  if (v.endAnchor) v.endAnchor = { ...v.endAnchor, node: rename(v.endAnchor.node) };
  return out;
}

/** One version in id space. */
function normalize(t: Topology): Normal {
  const ids = new Map(t.nodes.map((n) => [n.name, nodeId(n)]));
  const id = (name: string) => ids.get(name) ?? name;
  const links = t.links.map((l) =>
    create(LinkSchema, {
      ...l,
      a: l.a && { ...l.a, node: id(l.a.node) },
      b: l.b && { ...l.b, node: id(l.b.node) },
    }),
  );
  return {
    nodes: new Map(t.nodes.map((n) => [nodeId(n), mapReferences(n, ids)])),
    links: new Map(links.map((l) => [linkKey(l), l])),
    layout: new Map(Object.entries(t.layout).map(([name, l]) => [id(name), l])),
    buses: new Map(
      t.buses.map((b) => [
        b.name,
        create(BusSchema, { ...b, members: b.members.map((m) => ({ ...m, node: id(m.node) })) }),
      ]),
    ),
    busLayout: new Map(Object.entries(t.busLayout)),
    annotations: new Map(t.annotations.map((a) => [annotationId(a), withAnchors(a, id)])),
  };
}

/** A version with each end of a link and each member of a bus on its interface's identity in `base`. */
function withIdentities(v: Normal, base: Normal): Normal {
  const at = <T extends Endpoint>(e: T): T => {
    const node = v.nodes.get(e.node);
    const ids = node && identities(base.nodes.get(e.node)?.interfaces ?? [], node.interfaces);
    return { ...e, iface: ids?.get(e.iface) ?? e.iface };
  };
  const links = [...v.links.values()].map((l) =>
    create(LinkSchema, { ...l, a: l.a && at(l.a), b: l.b && at(l.b) }),
  );
  return {
    ...v,
    links: new Map(links.map((l) => [linkKey(l), l])),
    buses: new Map(
      [...v.buses].map(([key, b]) => [key, create(BusSchema, { ...b, members: b.members.map(at) })]),
    ),
  };
}

/** The merge of `mine` and `theirs` from their common `base`. */
export function mergeTopology(base: Topology, mine: Topology, theirs: Topology): Topology {
  const b = normalize(base);
  const m = withIdentities(normalize(mine), b);
  const t = withIdentities(normalize(theirs), b);
  const nodes = mergeKeyed(NodeSchema, b.nodes, m.nodes, t.nodes);
  const name = (id: string) => nodes.get(id)?.name;
  const names = new Map([b, m, t].flatMap((v) => [...v.nodes.keys()].map((id) => [id, name(id)] as const)));
  /** An end with its node and its interface as they are named now; undefined when either is gone. */
  const endNow = (e: Endpoint | undefined): Endpoint | undefined => {
    const node = e && nodes.get(e.node);
    if (!node) return undefined;
    const lists = [b, m, t].map((v) => v.nodes.get(e.node)?.interfaces ?? []);
    const iface = mergedNames(lists[0] ?? [], lists[1] ?? [], lists[2] ?? []).get(e.iface);
    return iface !== undefined && node.interfaces.some((i) => i.name === iface)
      ? create(EndpointSchema, { ...e, node: node.name, iface })
      : undefined;
  };

  // References to a node or an interface that is gone go with it; the rest take the node's merged name.
  const links = [...mergeKeyed(LinkSchema, b.links, m.links, t.links).values()].flatMap((l) => {
    const [a, z] = [endNow(l.a), endNow(l.b)];
    return a && z ? [create(LinkSchema, { ...l, a, b: z })] : [];
  });
  const layoutKeys = [...m.layout.keys(), ...[...t.layout.keys()].filter((k) => !m.layout.has(k))];
  const layout = Object.fromEntries(
    layoutKeys.flatMap((id) => {
      const l = mergeNodeLayout(b.layout.get(id), m.layout.get(id), t.layout.get(id));
      const n = name(id);
      return l === undefined || n === undefined ? [] : [[n, l] as const];
    }),
  );
  const buses = [...mergeKeyed(BusSchema, b.buses, m.buses, t.buses)].map(([key, bus]) =>
    create(BusSchema, {
      ...bus,
      // A member whose interface is gone goes with it, as with its node.
      members: mergeMembers(bus, b.buses.get(key), m.buses.get(key), t.buses.get(key)).flatMap(
        (e) => endNow(e) ?? [],
      ),
    }),
  );
  const busNames = new Set(buses.map((bus) => bus.name));
  const busLayout = Object.fromEntries(
    [...mergeKeyed(BusLayoutSchema, b.busLayout, m.busLayout, t.busLayout)].filter(([n]) => busNames.has(n)),
  );
  // An anchor to a node that is gone keeps its id: the backend drops it on save.
  const annotations = [
    ...mergeKeyed(AnnotationSchema, b.annotations, m.annotations, t.annotations).values(),
  ].map((a) => withAnchors(a, (id) => name(id) ?? id));

  // Theirs first: the backend keeps the types it holds. One no node names is dropped on save.
  const types = [...theirs.types, ...mine.types.filter((x) => !theirs.types.some((y) => y.id === x.id))];

  // A node only this tab has takes their version of its type, keeping its values as its own.
  const typed = (n: Node) => {
    const type = t.nodes.has(nodeId(n)) ? undefined : theirs.types.find((x) => x.id === n.type);
    return type ? overType(n, type) : n;
  };

  return create(TopologySchema, {
    types,
    nodes: [...nodes.values()].map((n) => mapReferences(typed(n), names)),
    links,
    layout,
    buses,
    busLayout,
    annotations,
  });
}
