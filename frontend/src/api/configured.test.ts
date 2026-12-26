import { clone, create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { DEFAULT_ICON } from '../icons/namedIcon';
import { copy, paste } from '../screens/scenarioEditor/canvas/clipboard';
import { nodeFromType } from '../screens/scenarioEditor/canvas/editorData';
import { configuredFields, overType, withDefault } from './configured';
import {
  NetworkDeviceConfigSchema,
  NodeSchema,
  NodeTypeSchema,
  TopologySchema,
  type Node,
} from './generated/heracles/v1/topology_pb';
import { configFromWire, configured } from './nodeConfig';
import { libraryFromWire, modelFromWire, modelToWire } from './topology';
import { mergeTopology } from './topologyMerge';

const icon = () => DEFAULT_ICON;
const LINUX = create(NodeTypeSchema, {
  id: 'linux',
  node: {
    runtime: 'image',
    category: 'endpoints',
    ui: { label: 'Linux', icon: 'Terminal' },
    image: { source: { case: 'ref', value: 'debian:12' } },
    env: ['LOG=info'],
    resolver: '10.0.0.53',
  },
});

/** A node of LINUX with its defaults but for `own`, which it configures. */
function node(own: Partial<Node> = {}, configured: string[] = []): Node {
  return create(NodeSchema, {
    ...clone(NodeSchema, LINUX.node ?? create(NodeSchema)),
    id: 'a',
    name: 'a',
    type: 'linux',
    ...own,
    configured,
  });
}
const topology = (n: Node) => create(TopologySchema, { types: [LINUX], nodes: [n] });

describe('configuredFields', () => {
  it('names what the node set and what changed, an emptied field included', () => {
    expect(configuredFields(node(), node())).toEqual([]);
    expect(configuredFields(node(), node({ env: [] }))).toEqual(['env']);
    // Set back to the default by hand, a field stays the node's own.
    expect(configuredFields(node({ env: ['X=1'] }, ['env']), node())).toEqual(['env']);
  });
});

describe('withDefault', () => {
  it('gives one field back to the type and leaves the others', () => {
    const back = withDefault(node({ env: [], resolver: '' }, ['env', 'resolver']), LINUX, 'env');
    expect(back).toMatchObject({ env: ['LOG=info'], resolver: '', configured: ['resolver'] });
  });
});

describe('overType', () => {
  it('gives a network device the mode of the type, and keeps its own settings', () => {
    const type = create(NodeTypeSchema, {
      id: 'edge',
      node: { runtime: 'network', networkDevice: { mode: 'firewall' } },
    });
    const pasted = (networkDevice: Node['networkDevice'], configured: string[]) =>
      overType(create(NodeSchema, { type: 'edge', runtime: 'network', networkDevice, configured }), type);
    const device = (nat = '') => create(NetworkDeviceConfigSchema, { mode: 'router', nat });
    expect(pasted(device('eth0'), ['network_device'])).toMatchObject({
      networkDevice: { mode: 'firewall', nat: 'eth0' },
      configured: ['network_device'],
    });
    // Another mode alone is not a setting of the node.
    expect(pasted(device(), [])).toMatchObject({ networkDevice: { mode: 'firewall' }, configured: [] });
  });
});

describe('a canvas over the scenario types', () => {
  it('sends a placed node with its type, configuring only what was edited', () => {
    const [type] = libraryFromWire([LINUX], icon);
    if (!type) throw new Error('no type');
    const empty = create(TopologySchema);
    const placed = nodeFromType(type, 'box', [0, 0]);
    const asPlaced = modelToWire({ ...modelFromWire(empty, icon), nodes: [placed] }, empty);
    expect(asPlaced.types.map((t) => t.id)).toEqual(['linux']);
    expect(asPlaced.nodes[0]?.configured).toEqual([]);
    const cfg = configFromWire(placed.node.wire);
    const draft = { ...cfg.draft, image: { ...cfg.draft.image, env: [] } };
    const wire = configured(placed.node.wire, { ...cfg, draft });
    const edited = { ...placed, node: { ...placed.node, wire } };
    const saved = modelToWire({ ...modelFromWire(empty, icon), nodes: [edited] }, empty);
    expect(saved.nodes[0]).toMatchObject({ env: [], configured: ['env'] });
  });

  it('shows a node of a type the library lacks as its own descriptor does', () => {
    const shown = modelFromWire(topology(node()), icon).nodes[0]?.node;
    expect(shown).toMatchObject({ type: 'Linux', category: 'endpoints', typeId: 'linux' });
    expect(shown?.descriptor?.id).toBe('linux');
  });
});

describe('a node pasted where its type has another version', () => {
  it('takes the version of the scenario and keeps its own values', () => {
    const newer = clone(NodeTypeSchema, LINUX);
    if (newer.node) newer.node.env = ['LOG=trace'];
    const there = create(TopologySchema, { types: [newer], nodes: [{ ...node(), env: ['LOG=trace'] }] });
    const clip = copy(modelFromWire(topology(node()), icon), 'other', ['a'], []);
    const model = modelFromWire(there, icon);
    const { content } = paste(model, clip, 0, 0);
    const saved = modelToWire({ ...model, nodes: [...content.nodes] }, there);
    expect(saved.types).toHaveLength(1);
    expect(saved.types[0]?.node?.env).toEqual(['LOG=trace']);
    expect(saved.nodes.map((n) => [n.env, n.configured])).toEqual([
      [['LOG=trace'], []],
      [['LOG=info'], ['env']],
    ]);
  });
});

describe('mergeTopology of configured fields', () => {
  const merged = (base: Node, mine: Node, theirs: Node) =>
    mergeTopology(topology(base), topology(mine), topology(theirs)).nodes[0];

  it('keeps the fields each side configured', () => {
    expect(
      merged(node(), node({ env: ['A=1'] }, ['env']), node({ resolver: '' }, ['resolver'])),
    ).toMatchObject({
      env: ['A=1'],
      resolver: '',
      configured: ['env', 'resolver'],
    });
  });

  it('takes a field and its mark from one side when one resets what the other edits', () => {
    const base = node({ env: ['A=1'] }, ['env']);
    const edit = node({ env: ['A=2'] }, ['env']);
    expect(merged(base, edit, node())).toMatchObject({ env: ['A=2'], configured: ['env'] });
    expect(merged(base, node(), edit)).toMatchObject({ env: ['LOG=info'], configured: [] });
  });

  it('keeps the types of both sides, theirs of the same id', () => {
    const own = create(NodeTypeSchema, { id: 'mine' });
    const theirs = create(NodeTypeSchema, { id: 'linux', node: { category: 'theirs' } });
    const out = mergeTopology(
      create(TopologySchema),
      create(TopologySchema, { types: [LINUX, own] }),
      create(TopologySchema, { types: [theirs] }),
    );
    expect(out.types.map((t) => [t.id, t.node?.category])).toEqual([
      ['linux', 'theirs'],
      ['mine', undefined],
    ]);
  });
});
