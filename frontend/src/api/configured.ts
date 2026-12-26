import { clone, create } from '@bufbuild/protobuf';
import { NodeSchema, NodeTypeSchema, type Node, type NodeType } from './generated/heracles/v1/topology_pb';
import { same } from './same';

/*
 * A node of the scenario sets some of its fields itself, listed by name in Node.configured; every
 * other field has the default of its type.
 */

/** The fields of a node that are its own or its type's alone, never configured. */
const FIXED = new Set(['id', 'name', 'type', 'ui', 'category', 'configured']);

/** The fields a node can configure. */
export const CONFIGURABLE = NodeSchema.fields.filter((f) => !FIXED.has(f.name));

const valueOf = (n: Node, localName: string) => (n as unknown as Record<string, unknown>)[localName];

/** Whether `after` sets a field otherwise than `before`: another value, or no longer a default. */
function fieldChanged(before: Node, after: Node, f: (typeof CONFIGURABLE)[number]): boolean {
  return (
    before.configured.includes(f.name) !== after.configured.includes(f.name) ||
    !same(valueOf(before, f.localName), valueOf(after, f.localName))
  );
}

/** The fields `after` configures, sorted as the backend lists them: those `before` did, and those with another value than in it. */
export function configuredFields(before: Node, after: Node): string[] {
  return CONFIGURABLE.filter(
    (f) =>
      before.configured.includes(f.name) || !same(valueOf(before, f.localName), valueOf(after, f.localName)),
  )
    .map((f) => f.name)
    .sort();
}

/**
 * The node over another version of its type, keeping every value it has but the mode of its network
 * device, which is the type's: a field whose value is not that version's default becomes the node's own.
 */
export function overType(node: Node, type: NodeType): Node {
  const defaults = clone(NodeSchema, type.node ?? create(NodeSchema));
  defaults.configured = node.configured;
  const out = clone(NodeSchema, node);
  if (out.networkDevice) out.networkDevice.mode = defaults.networkDevice?.mode ?? '';
  out.configured = configuredFields(defaults, out);
  return out;
}

/** The node with field `name` back to the default of its type. */
export function withDefault(node: Node, type: NodeType, name: string): Node {
  const f = CONFIGURABLE.find((x) => x.name === name);
  const defaults = clone(NodeSchema, type.node ?? create(NodeSchema));
  return create(NodeSchema, {
    ...clone(NodeSchema, node),
    ...(f && { [f.localName]: valueOf(defaults, f.localName) }),
    configured: node.configured.filter((c) => c !== name),
  });
}

/**
 * Gives the merged node `out`, field by field, the value and the configured mark of one same side:
 * mine where I changed the field, theirs otherwise.
 */
export function mergeConfigured(out: Node, base: Node, mine: Node, theirs: Node): Node {
  const configured: string[] = [];
  for (const f of CONFIGURABLE) {
    const side = fieldChanged(base, mine, f) ? mine : theirs;
    (out as unknown as Record<string, unknown>)[f.localName] = valueOf(side, f.localName);
    if (side.configured.includes(f.name)) configured.push(f.name);
  }
  out.configured = configured.sort();
  return out;
}

/** The types `nodes` name, once each, to send with them. */
export function typesOf(nodes: readonly { descriptor?: NodeType }[]): NodeType[] {
  const types = new Map<string, NodeType>();
  for (const { descriptor } of nodes)
    if (descriptor && !types.has(descriptor.id))
      types.set(
        descriptor.id,
        create(NodeTypeSchema, {
          id: descriptor.id,
          ...(descriptor.node && { node: descriptor.node }),
        }),
      );
  return [...types.values()].sort((a, b) => (a.id < b.id ? -1 : 1));
}
