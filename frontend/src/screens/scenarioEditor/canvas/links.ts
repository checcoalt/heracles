import { linkKey, type SceneBus, type SceneLink } from '../topology/TopologyScene';

export { linkKey };
import type { Conditioning, Medium } from '../topology/types';
import type { CanvasModel } from './model';

const MEDIUM: Record<Medium, string> = { ethernet: 'Ethernet', wifi: 'Wi-Fi', can: 'CAN' };

/** "Ethernet, plc-1 eth1 to sw-1 eth2". */
export function linkLabel(l: SceneLink, medium: Medium): string {
  return `${MEDIUM[medium]}, ${l.a.node} ${l.a.iface} to ${l.b.node} ${l.b.iface}`;
}

/** The medium of a link, read from its first end's interface. */
export function linkMedium(model: CanvasModel, l: SceneLink): Medium {
  const node = model.nodes.find((n) => n.node.name === l.a.node);
  return node?.node.interfaces.find((i) => i.name === l.a.iface)?.medium ?? 'ethernet';
}

/** The link whose key is `key`, if any. */
export function findLink(model: CanvasModel, key: string): SceneLink | undefined {
  return model.links.find((l) => linkKey(l) === key);
}

/** The link that leaves this interface, if any. */
export function linkAt(model: CanvasModel, node: string, iface: string): SceneLink | undefined {
  return model.links.find(
    (l) => (l.a.node === node && l.a.iface === iface) || (l.b.node === node && l.b.iface === iface),
  );
}

/** The model without that link, its two interfaces free again. */
export function removeLink(model: CanvasModel, key: string): CanvasModel {
  const link = findLink(model, key);
  if (!link) return model;
  const freed = new Set([`${link.a.node}.${link.a.iface}`, `${link.b.node}.${link.b.iface}`]);
  return {
    ...model,
    links: model.links.filter((l) => l !== link),
    nodes: model.nodes.map((n) =>
      n.node.interfaces.some((i) => freed.has(`${n.node.name}.${i.name}`))
        ? {
            ...n,
            node: {
              ...n.node,
              interfaces: n.node.interfaces.map((i) => {
                if (!freed.has(`${n.node.name}.${i.name}`)) return i;
                const free = { ...i };
                delete free.linkedTo;
                return free;
              }),
            },
          }
        : n,
    ),
  };
}

/** The model with that link's two directions conditioned; empty fields are dropped. */
export function setConditioning(
  model: CanvasModel,
  key: string,
  aToB: Conditioning,
  bToA: Conditioning,
): CanvasModel {
  return {
    ...model,
    links: model.links.map((l) => (linkKey(l) === key ? { ...l, aToB: clean(aToB), bToA: clean(bToA) } : l)),
  };
}

/** A conditioning without its absent fields, so a clean direction is `{}`. */
function clean(c: Conditioning): Conditioning {
  return Object.fromEntries(Object.entries(c).filter(([, v]) => v !== undefined && v !== null));
}

/** Whether a direction does anything to its frames. */
export function isConditioned(c: Conditioning | undefined): boolean {
  return c !== undefined && Object.values(c).some((v) => v !== undefined && v !== 0);
}

/** What is wrong with a direction, field by field; empty when it is valid. */
export function conditioningErrors(c: Conditioning): Partial<Record<keyof Conditioning, string>> {
  return c.jitterMs !== undefined && c.jitterMs > 0 && !c.delayMs
    ? { jitterMs: 'Jitter needs a delay.' }
    : {};
}

/** The CAN bitrates the bus dialog offers, with their labels. */
export const CAN_BITRATES: readonly { value: string; label: string; text: string }[] = [
  { value: '125000', label: '125k', text: '125 kbit/s' },
  { value: '250000', label: '250k', text: '250 kbit/s' },
  { value: '500000', label: '500k', text: '500 kbit/s' },
  { value: '1000000', label: '1M', text: '1 Mbit/s' },
];

/** The model with that bus at a new bitrate, its members' interfaces too. */
export function setBusBitrate(model: CanvasModel, name: string, text: string): CanvasModel {
  return {
    ...model,
    buses: model.buses.map((b) => (b.name === name ? { ...b, bitrate: text } : b)),
    nodes: model.nodes.map((n) =>
      n.node.interfaces.some((i) => i.bus === name)
        ? {
            ...n,
            node: {
              ...n.node,
              interfaces: n.node.interfaces.map((i) => (i.bus === name ? { ...i, bitrate: text } : i)),
            },
          }
        : n,
    ),
  };
}

/** Why a bus cannot take this name; undefined when it can. */
export function busNameError(model: CanvasModel, current: string, name: string): string | undefined {
  if (name === '') return 'Enter a name.';
  if (!/^[a-z0-9][a-z0-9-]*$/.test(name)) return 'Use lowercase letters, digits and dashes, as in can-a.';
  if (name !== current && model.buses.some((b) => b.name === name)) return `A bus is already named ${name}.`;
  if (model.nodes.some((n) => n.node.name === name)) return `A node is already named ${name}.`;
  return undefined;
}

/** The model with that bus renamed, its members' interfaces following. */
export function renameBus(model: CanvasModel, from: string, to: string): CanvasModel {
  if (from === to) return model;
  return {
    ...model,
    buses: model.buses.map((b) => (b.name === from ? { ...b, name: to } : b)),
    nodes: model.nodes.map((n) =>
      n.node.interfaces.some((i) => i.bus === from)
        ? {
            ...n,
            node: {
              ...n.node,
              interfaces: n.node.interfaces.map((i) => (i.bus === from ? { ...i, bus: to } : i)),
            },
          }
        : n,
    ),
  };
}

/** The model with a new bus, which must not share a name with a node or another bus. */
export function addBus(model: CanvasModel, bus: SceneBus): CanvasModel {
  return { ...model, buses: [...model.buses, bus] };
}

/** The model without that bus; its members keep their CAN interfaces, tapping nothing. */
export function removeBus(model: CanvasModel, name: string): CanvasModel {
  return {
    ...model,
    buses: model.buses.filter((b) => b.name !== name),
    nodes: model.nodes.map((n) =>
      n.node.interfaces.some((i) => i.bus === name)
        ? {
            ...n,
            node: {
              ...n.node,
              interfaces: n.node.interfaces.map((i) => {
                if (i.bus !== name) return i;
                const free = { ...i };
                delete free.bus;
                return free;
              }),
            },
          }
        : n,
    ),
  };
}

/** The model with each bus's taps of `node` read again from that node's CAN interfaces. */
export function syncTaps(model: CanvasModel, node: string): CanvasModel {
  const ifaces = model.nodes.find((n) => n.node.name === node)?.node.interfaces ?? [];
  return {
    ...model,
    buses: model.buses.map((b) => {
      const wanted = ifaces.filter((i) => i.medium === 'can' && i.bus === b.name).map((i) => i.name);
      // Taps still wanted keep their place; new ones go last.
      const kept = b.taps.filter((t) => t.node !== node || wanted.includes(t.iface));
      const added = wanted.filter((w) => !kept.some((t) => t.node === node && t.iface === w));
      return { ...b, taps: [...kept, ...added.map((iface) => ({ node, iface }))] };
    }),
  };
}
