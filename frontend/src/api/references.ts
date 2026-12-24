import { clone } from '@bufbuild/protobuf';
import { isIpv4 } from '../format/ip';
import { configuredFields } from './configured';
import { NodeSchema, type Node } from './generated/heracles/v1/topology_pb';
import { same } from './same';

/*
 * The settings of a node that name another node or a bus: its resolver, its DNS records and its
 * CANopen bindings. They follow a rename, and go with what they name.
 */

/**
 * What becomes of each name that exists: its new one, or undefined when it is gone. Names can hold
 * dots, so every node is listed, the ones that stay too: "ns.backup" is not an interface of "ns".
 */
export type Names = ReadonlyMap<string, string | undefined>;

/** The names of all `nodes`, each as it is but for those `changes` lists. */
export function namesOf(nodes: readonly { node: { name: string } }[], changes: Names): Names {
  return new Map([...nodes.map(({ node }) => [node.name, node.name] as const), ...changes]);
}

const NONE: Names = new Map();

/** A reference to a node ("dns-1") or to its interface ("dns-1.eth1") after `names`; undefined when it is gone. */
function follow(target: string, names: Names): string | undefined {
  if (isIpv4(target)) return target;
  // The longest name that is listed is the node's.
  for (let end = target.length; end > 0; end = target.lastIndexOf('.', end - 1)) {
    const name = target.slice(0, end);
    if (!names.has(name)) continue;
    const to = names.get(name);
    return to === undefined ? undefined : to + target.slice(end);
  }
  return target;
}

/** The entries whose value is still there, each at its new value. */
function followed(
  entries: Readonly<Record<string, string>>,
  to: (key: string, value: string) => string | undefined,
) {
  return Object.fromEntries(
    Object.entries(entries).flatMap(([k, v]) => {
      const next = to(k, v);
      return next === undefined ? [] : [[k, next] as const];
    }),
  );
}

/** A copy of `node` with its references following `nodes` and `buses`. */
export function mapReferences(node: Node, nodes: Names, buses: Names = NONE): Node {
  const out = clone(NodeSchema, node);
  out.resolver = follow(out.resolver, nodes) ?? '';
  if (out.dns) out.dns.records = followed(out.dns.records, (_, target) => follow(target, nodes));
  for (const b of out.protocols)
    if (b.protocol === 'canopen')
      b.config = followed(b.config, (key, value) =>
        key === 'target' ? follow(value, nodes) : key === 'bus' ? follow(value, buses) : value,
      );
  return out;
}

/** `node` after a rename or a removal: a reference that changed is a setting of the node's own. */
export function withReferences(node: Node, nodes: Names, buses: Names = NONE): Node {
  const out = mapReferences(node, nodes, buses);
  if (same(node, out)) return node;
  out.configured = configuredFields(node, out);
  return out;
}
