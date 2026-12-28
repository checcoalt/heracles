import { clone } from '@bufbuild/protobuf';
import { isIpv4 } from '../format/ip';
import { configuredFields } from './configured';
import { NodeSchema, type Node } from './generated/heracles/v1/topology_pb';
import { same } from './same';

/*
 * The settings of a node that name another node: its resolver and its DNS records. They follow a
 * rename, and go with what they name. The rules of a network device and the CANopen and GOOSE bindings
 * name the node's own interfaces: they follow a rename, and stay when an interface goes, for the check
 * to report.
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

/** A copy of `node` with its references following `nodes`. */
export function mapReferences(node: Node, nodes: Names): Node {
  const out = clone(NodeSchema, node);
  out.resolver = follow(out.resolver, nodes) ?? '';
  if (out.dns)
    out.dns.records = Object.fromEntries(
      Object.entries(out.dns.records).flatMap(([name, target]) => {
        const next = follow(target, nodes);
        return next === undefined ? [] : [[name, next] as const];
      }),
    );
  return out;
}

/** `node` after a rename or a removal: a reference that changed is a setting of the node's own. */
export function withReferences(node: Node, nodes: Names): Node {
  return ownChanges(node, mapReferences(node, nodes));
}

/**
 * The name each interface of `before` has in `after`: a new name in the place of one that is gone is a
 * rename. Lists of another length tell none.
 */
export function renamedInterfaces(
  before: readonly { name: string }[],
  after: readonly { name: string }[],
): Map<string, string> {
  const has = (list: readonly { name: string }[], name: string) => list.some((i) => i.name === name);
  return new Map(
    before.map(({ name }, k) => {
      const next = before.length === after.length ? (after[k]?.name ?? name) : name;
      return [name, has(after, name) || has(before, next) ? name : next];
    }),
  );
}

/**
 * `node` with its rules and its CANopen and GOOSE bindings following the interfaces renamed from
 * `before` to `after`:
 * an old name that is gone for a new one in its place. Lists of another length tell no rename.
 */
export function withInterfaces(
  node: Node,
  before: readonly { name: string }[],
  after: readonly { name: string }[],
): Node {
  if (before.length !== after.length) return node;
  const names: Names = renamedInterfaces(before, after);
  // A VLAN's sub-interface ("eth1.10") follows the interface it is on.
  const to = (iface: string) => follow(iface, names) ?? iface;
  const out = clone(NodeSchema, node);
  for (const { protocol, config } of out.protocols)
    if (['canopen', 'goose', 'goose_icd'].includes(protocol) && config.iface) config.iface = to(config.iface);
  const d = out.networkDevice;
  if (!d) return ownChanges(node, out);
  d.nat = to(d.nat);
  for (const m of d.mirrors) [m.from, m.to] = [to(m.from), to(m.to)];
  for (const f of d.forwardAllow) [f.inIface, f.outIface] = [to(f.inIface), to(f.outIface)];
  const r = d.routing;
  const rules: { iface: string }[] = [
    ...d.vlans,
    ...d.rateLimit,
    ...(r?.ospf?.interfaces ?? []),
    ...(r?.rip?.interfaces ?? []),
    ...(r?.isis?.interfaces ?? []),
    ...(r?.vrrp ?? []),
  ];
  for (const rule of rules) rule.iface = to(rule.iface);
  return ownChanges(node, out);
}

/** `out`, a changed copy of `node`, with what changed marked as the node's own; `node` when nothing did. */
function ownChanges(node: Node, out: Node): Node {
  if (same(node, out)) return node;
  out.configured = configuredFields(node, out);
  return out;
}
