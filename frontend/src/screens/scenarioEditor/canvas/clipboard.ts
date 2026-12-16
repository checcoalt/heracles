import { moveDrawing } from '../drawings/drawGeometry';
import type { Drawing, FlowEnd } from '../drawings/types';
import type { PlacedNode, SceneLink } from '../topology/TopologyScene';
import { addressOf, nextFreeAddress } from './ipv4';

/** What the canvas holds that copy and paste move around. */
export interface CanvasContent {
  nodes: readonly PlacedNode[];
  links: readonly SceneLink[];
  drawings: readonly Drawing[];
}

/** A copied piece of a topology: the nodes, the links among them and the drawings, as they were. */
export interface Clip {
  /** The scenario it came from, for the toast ("from swat-s2"). */
  source: string;
  nodes: readonly PlacedNode[];
  links: readonly SceneLink[];
  drawings: readonly Drawing[];
}

/** What a paste changed so the toast can say it. */
export interface PasteReport {
  /** Original name to the pasted copy's name. */
  renamed: ReadonlyMap<string, string>;
  /** "plc-2 got 10.10.0.12". */
  readdressed: readonly { node: string; address: string }[];
}

/**
 * The clip of the given nodes and drawings: links only when both ends are copied, flows only when
 * their attached ends are copied too.
 */
export function copy(
  content: CanvasContent,
  source: string,
  nodes: readonly string[],
  drawings: readonly string[],
): Clip {
  const names = new Set(nodes);
  const keepEnd = (e: FlowEnd) => 'x' in e || names.has(e.node);
  return {
    source,
    nodes: content.nodes.filter((n) => names.has(n.node.name)),
    links: content.links.filter((l) => names.has(l.a.node) && names.has(l.b.node)),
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
 * address a free one in its subnet, so no two nodes share a name or an IP; links and flows follow
 * the new names. Pasting into another scenario works the same way.
 */
export function paste(
  content: CanvasContent,
  clip: Clip,
  dx: number,
  dy: number,
): { content: CanvasContent; report: PasteReport; pasted: { nodes: string[]; drawings: string[] } } {
  const taken = new Set(content.nodes.map((n) => n.node.name));
  const used = usedAddresses(content.nodes);
  const renamed = new Map<string, string>();
  const readdressed: { node: string; address: string }[] = [];

  const nodes = clip.nodes.map((p) => {
    const name = freeName(p.node.name, taken);
    taken.add(name);
    renamed.set(p.node.name, name);
    const interfaces = p.node.interfaces.map((i) => {
      // A copy starts unlinked and not running: its far ends and live state stay with the original.
      const rest = { ...i };
      delete rest.linkedTo;
      delete rest.live;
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
    // A copy is a node of its own: a new id, with the original as the origin of its settings.
    return { node: { ...p.node, id: crypto.randomUUID(), name, interfaces }, x: p.x + dx, y: p.y + dy };
  });

  const rename = (n: string) => renamed.get(n) ?? n;
  const links = clip.links.map((l) => ({
    a: { node: rename(l.a.node), iface: l.a.iface },
    b: { node: rename(l.b.node), iface: l.b.iface },
  }));
  // A pasted node's interfaces know their far end again from the pasted links.
  const linkedNodes = nodes.map((p) => ({
    ...p,
    node: {
      ...p.node,
      interfaces: p.node.interfaces.map((i) => {
        const l = links.find(
          (x) =>
            (x.a.node === p.node.name && x.a.iface === i.name) ||
            (x.b.node === p.node.name && x.b.iface === i.name),
        );
        if (!l) return i;
        const far = l.a.node === p.node.name && l.a.iface === i.name ? l.b : l.a;
        return { ...i, linkedTo: `${far.node} ${far.iface}` };
      }),
    },
  }));

  const renameEnd = (e: FlowEnd): FlowEnd => ('x' in e ? e : { ...e, node: rename(e.node) });
  const drawings = clip.drawings.map((d) => {
    const moved = moveDrawing({ ...d, id: newDrawingId(d.kind) }, dx, dy);
    return moved.kind === 'flow' ? { ...moved, from: renameEnd(moved.from), to: renameEnd(moved.to) } : moved;
  });

  return {
    content: {
      nodes: [...content.nodes, ...linkedNodes],
      links: [...content.links, ...links],
      drawings: [...content.drawings, ...drawings],
    },
    report: { renamed, readdressed },
    pasted: { nodes: linkedNodes.map((n) => n.node.name), drawings: drawings.map((d) => d.id) },
  };
}

/** The toast after a paste: "Pasted 2 nodes from swat-s2. plc-2 got 10.10.0.12, hmi-2 got 10.10.0.22." */
export function pasteMessage(clip: Clip, report: PasteReport, here: string): string {
  const n = clip.nodes.length;
  const d = clip.drawings.length;
  const what = [
    ...(n > 0 ? [`${String(n)} node${n === 1 ? '' : 's'}`] : []),
    ...(d > 0 ? [`${String(d)} drawing${d === 1 ? '' : 's'}`] : []),
  ].join(' and ');
  const from = clip.source === here ? '' : ` from ${clip.source}`;
  const addresses = report.readdressed.map((r) => `${r.node} got ${r.address}`).join(', ');
  return `Pasted ${what}${from}.${addresses ? ` ${addresses}.` : ''}`;
}
