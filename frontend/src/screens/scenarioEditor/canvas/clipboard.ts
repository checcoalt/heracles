import { overType } from '../../../api/configured';
import { newId } from '../../../api/newId';
import { namesOf, withReferences } from '../../../api/references';
import { count } from '../../../format/plural';
import { moveDrawing } from '../drawings/drawGeometry';
import type { Drawing, FlowEnd } from '../drawings/types';
import type { PlacedNode, SceneBus, SceneLink } from '../topology/TopologyScene';
import { addressOf, nextFreeAddress } from './ipv4';
import type { CanvasModel } from './model';

/** A copied piece of a topology: the nodes, the links and buses among them and the drawings, as they were. */
export interface Clip {
  /** The scenario it came from, for the toast ("from swat-s2"). */
  source: string;
  nodes: readonly PlacedNode[];
  links: readonly SceneLink[];
  buses: readonly SceneBus[];
  drawings: readonly Drawing[];
  /** Every node and bus where it was copied, which its settings may name. */
  names: { nodes: readonly string[]; buses: readonly string[] };
}

/** What a paste changed so the toast can say it. */
export interface PasteReport {
  /** Original name to the pasted copy's name. */
  renamed: ReadonlyMap<string, string>;
  /** "plc-2 got 10.10.0.12". */
  readdressed: readonly { node: string; address: string }[];
}

/**
 * The clip of the given nodes and drawings: links only when both ends are copied, a bus with those of
 * its members that are when they are at least two, flows only when their attached ends are copied too.
 */
export function copy(
  content: CanvasModel,
  source: string,
  nodes: readonly string[],
  drawings: readonly string[],
): Clip {
  const names = new Set(nodes);
  const keepEnd = (e: FlowEnd) => 'x' in e || names.has(e.node);
  return {
    source,
    names: { nodes: content.nodes.map((n) => n.node.name), buses: content.buses.map((b) => b.name) },
    nodes: content.nodes.filter((n) => names.has(n.node.name)),
    links: content.links.filter((l) => names.has(l.a.node) && names.has(l.b.node)),
    buses: content.buses
      .map((b) => ({ ...b, members: b.members.filter((m) => names.has(m.node)) }))
      .filter((b) => b.members.length > 1),
    drawings: content.drawings.filter(
      (d) => drawings.includes(d.id) && (d.kind !== 'flow' || (keepEnd(d.from) && keepEnd(d.to))),
    ),
  };
}

/** The next free name for a copy: the original's stem with the lowest free number ("plc-2"). */
export function freeName(original: string, taken: ReadonlySet<string>): string {
  const stem = original.replace(/-\d+$/, '');
  for (let n = 2; ; n++) {
    const name = `${stem}-${String(n)}`;
    if (!taken.has(name)) return name;
  }
}

let pasteCount = 0;
/** A drawing id unique in this page. */
function newDrawingId(kind: string): string {
  pasteCount += 1;
  return `${kind}-paste-${String(Date.now())}-${String(pasteCount)}`;
}

/** Every address in use on the canvas, without prefix. */
function usedAddresses(nodes: readonly PlacedNode[]): Set<string> {
  const used = new Set<string>();
  for (const n of nodes) {
    for (const i of n.node.interfaces) {
      const a = addressOf(i.address);
      if (a) used.add(a);
    }
  }
  return used;
}

/**
 * The content with the clip pasted, moved by (dx, dy): every node gets a free name and every
 * address a free one in its subnet, so no two nodes share a name or an address; a bus gets a free name
 * too, and links, buses and flows follow the new names. Pasting into another scenario works the same way.
 */
export function paste(
  content: CanvasModel,
  clip: Clip,
  dx: number,
  dy: number,
): { content: CanvasModel; report: PasteReport; pasted: { nodes: string[]; drawings: string[] } } {
  const taken = new Set([...content.nodes.map((n) => n.node.name), ...content.buses.map((b) => b.name)]);
  const used = usedAddresses(content.nodes);
  const renamed = new Map<string, string>();
  const readdressed: { node: string; address: string }[] = [];

  const nodes = clip.nodes.map((p) => {
    const name = freeName(p.node.name, taken);
    taken.add(name);
    renamed.set(p.node.name, name);
    const interfaces = p.node.interfaces.map((i) => {
      const rest = { ...i };
      // Two interfaces cannot share a hardware address: the copy's comes from its node's name.
      delete rest.mac;
      const cur = addressOf(i.address);
      if (!i.address || !cur || !used.has(cur)) {
        if (cur) used.add(cur);
        return rest;
      }
      const next = nextFreeAddress(i.address, used);
      if (!next) return rest;
      const bare = addressOf(next);
      if (bare) used.add(bare);
      readdressed.push({ node: name, address: bare ?? next });
      return { ...rest, address: next };
    });
    // A scenario holds one version of a type: the copy takes the one here and keeps its own values.
    const here = content.nodes.find((n) => n.node.descriptor && n.node.typeId === p.node.typeId)?.node;
    const typed = here?.descriptor && {
      descriptor: here.descriptor,
      type: here.type,
      icon: here.icon,
      category: here.category,
    };
    const wire = here?.descriptor ? overType(p.node.wire, here.descriptor) : p.node.wire;
    // A copy is a node of its own: a new id, with all the settings of the original.
    return {
      node: { ...p.node, ...typed, wire, id: newId(), name, interfaces },
      x: p.x + dx,
      y: p.y + dy,
    };
  });

  // A copy names the copies pasted with it, not the originals; what is not here is not named.
  const gone = (list: readonly string[]) => new Map(list.map((n) => [n, undefined]));
  const nodeNames = new Map([...gone(clip.names.nodes), ...namesOf(content.nodes, renamed)]);
  const rename = (n: string) => renamed.get(n) ?? n;
  const buses = clip.buses.map((b) => {
    const name = freeName(b.name, taken);
    taken.add(name);
    const members = b.members.map((m) => ({ ...m, node: rename(m.node) }));
    return { ...b, id: newId(), name, members, x: b.x + dx, y: b.y + dy };
  });
  const busNames = new Map([
    ...gone(clip.names.buses),
    ...content.buses.map((b) => [b.name, b.name] as const),
    ...clip.buses.map((b, i) => [b.name, buses[i]?.name] as const),
  ]);
  const pastedNodes = nodes.map((p) => ({
    ...p,
    node: { ...p.node, wire: withReferences(p.node.wire, nodeNames, busNames) },
  }));
  const links = clip.links.map((l) => ({
    ...l,
    a: { node: rename(l.a.node), iface: l.a.iface },
    b: { node: rename(l.b.node), iface: l.b.iface },
  }));
  const renameEnd = (e: FlowEnd): FlowEnd => ('x' in e ? e : { ...e, node: rename(e.node) });
  const drawings = clip.drawings.map((d) => {
    const moved = moveDrawing({ ...d, id: newDrawingId(d.kind) }, dx, dy);
    return moved.kind === 'flow' ? { ...moved, from: renameEnd(moved.from), to: renameEnd(moved.to) } : moved;
  });

  return {
    content: {
      nodes: [...content.nodes, ...pastedNodes],
      links: [...content.links, ...links],
      buses: [...content.buses, ...buses],
      drawings: [...content.drawings, ...drawings],
    },
    report: { renamed, readdressed },
    pasted: { nodes: nodes.map((n) => n.node.name), drawings: drawings.map((d) => d.id) },
  };
}

/** The toast after a paste: "Pasted 2 nodes from swat-s2. plc-2 got 10.10.0.12, hmi-2 got 10.10.0.22." */
export function pasteMessage(clip: Clip, report: PasteReport, here: string): string {
  const n = clip.nodes.length;
  const d = clip.drawings.length;
  const what = [...(n > 0 ? [count(n, 'node')] : []), ...(d > 0 ? [count(d, 'drawing')] : [])].join(' and ');
  const from = clip.source === here ? '' : ` from ${clip.source}`;
  const addresses = report.readdressed.map((r) => `${r.node} got ${r.address}`).join(', ');
  return `Pasted ${what}${from}.${addresses ? ` ${addresses}.` : ''}`;
}
