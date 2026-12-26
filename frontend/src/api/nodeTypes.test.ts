import { create } from '@bufbuild/protobuf';
import { describe, expect, it, vi } from 'vitest';
import { EMPTY_IMAGE, EMPTY_VM } from '../features/nodeTypes/defaults';
import type { CustomNodeType } from '../features/nodeTypes/types';
import { NodeTypeSchema } from './generated/heracles/v1/topology_pb';
import { DEFAULT_ICON } from '../icons/namedIcon';

const management = vi.hoisted(() => ({
  listNodeTypes: vi.fn(),
  createNodeType: vi.fn(() => Promise.resolve({ revision: 'n1' })),
  updateNodeType: vi.fn(() => Promise.resolve({ revision: 'n2' })),
  getNodeTypeFile: vi.fn(() => Promise.resolve({ yaml: '# by hand\n', path: '/custom/mine.yaml' })),
  deleteNodeType: vi.fn(() => Promise.resolve({})),
}));
vi.mock('./client', async (real) => ({
  ...(await real<typeof import('./client')>()),
  managementClient: management,
}));

const { nodeToWire, nodeTypesApi, typeFromWire } = await import('./nodeTypes');
const { libraryFromWire } = await import('./topology');

const DVWA: CustomNodeType = {
  id: 'dvwa',
  name: 'DVWA',
  description: 'A vulnerable web app.',
  icon: 'bug',
  category: 'attack',
  runtime: 'image',
  resolver: '',
  image: {
    ...EMPTY_IMAGE,
    ref: 'vulnerables/web-dvwa:latest',
    ports: ['8080:80/tcp'],
    egress: 'allowlist',
    allow: ['deb.debian.org'],
    cpu: '1.5',
    memoryMib: 512,
    capAdd: ['NET_ADMIN'],
    pidsLimit: 256,
    env: ['A=1'],
  },
  revision: 'r1',
};

describe('nodeToWire and typeFromWire', () => {
  it('carry a container type there and back unchanged', () => {
    const node = nodeToWire(DVWA);
    expect(node.runtime).toBe('image');
    expect(node.egress?.mode).toBe('allowlist');
    expect(node.security?.capAdd).toEqual(['NET_ADMIN']);
    expect(node.resources?.cpu).toBe(1.5);
    const back = typeFromWire(create(NodeTypeSchema, { id: 'dvwa', custom: true, node, revision: 'r1' }));
    expect(back).toEqual(DVWA);
  });

  it('carry a vm type there and back, unset traits reading as their defaults', () => {
    const vm: CustomNodeType = {
      ...DVWA,
      runtime: 'vm',
      image: undefined as never,
      vm: { ...EMPTY_VM, disk: 'zephyr.elf', boot: 'kernel', kernelArgs: 'console=ttyS0', accel: 'emulated' },
    };
    delete (vm as { image?: unknown }).image;
    const node = nodeToWire(vm);
    expect(node.vm?.boot).toBe('kernel');
    expect(typeFromWire(create(NodeTypeSchema, { id: 'dvwa', node, revision: 'r1' }))).toEqual(vm);
    const bare = typeFromWire(
      create(NodeTypeSchema, { id: 'x', node: { runtime: 'vm', vm: { disk: 'd.qcow2' } } }),
    );
    expect(bare.vm).toEqual({ ...EMPTY_VM, disk: 'd.qcow2' });
    expect(bare.name).toBe('x');
  });

  it('send back what the page does not edit, with the packages it does', () => {
    const base = create(NodeTypeSchema, {
      id: 'kali',
      node: {
        runtime: 'image',
        image: {
          source: {
            case: 'packages',
            value: { base: 'kalilinux/kali-rolling', apt: ['nmap'], pip: ['scapy'] },
          },
        },
        protocols: [{}],
        security: { securityOpt: ['seccomp=unconfined'] },
      },
    });
    const shown = typeFromWire(base);
    if (!shown.image) throw new Error('no image');
    expect(shown.image).toMatchObject({
      source: 'packages',
      base: 'kalilinux/kali-rolling',
      apt: ['nmap'],
      pip: ['scapy'],
    });
    const node = nodeToWire({ ...shown, name: 'Kali 2' }, base.node);
    expect(node.ui?.label).toBe('Kali 2');
    expect(node.image).toEqual(base.node?.image);
    expect(node.protocols).toHaveLength(1);
    expect(node.security?.securityOpt).toEqual(['seccomp=unconfined']);
    const image = { ...shown.image, base: 'debian:12', apt: ['nmap', ' hydra ', ''], pip: [] };
    expect(nodeToWire({ ...shown, image }, base.node).image?.source).toMatchObject({
      case: 'packages',
      value: { base: 'debian:12', apt: ['nmap', 'hydra'], pip: [] },
    });
  });

  it('keep the runtime of a type the form shows as a container, and set only what was edited', () => {
    const type = create(NodeTypeSchema, { id: 'px', node: { runtime: 'proxy' } });
    const saved = nodeToWire(typeFromWire(type), type.node);
    expect(saved.runtime).toBe('proxy');
    // A proxy with an egress is refused.
    expect(saved.egress).toBeUndefined();
    expect(saved.security).toBeUndefined();
  });

  it('writes no process limit, a lifted one and a number, each as it is read', () => {
    const node = nodeToWire(DVWA);
    if (DVWA.image)
      expect(
        nodeToWire({ ...DVWA, image: { ...DVWA.image, pidsLimit: null } }, node).security?.pidsLimit,
      ).toBeUndefined();
    const lifted = create(NodeTypeSchema, {
      id: 'x',
      node: { runtime: 'image', security: { pidsLimit: 0n } },
    });
    const shown = typeFromWire(lifted);
    if (!shown.image) throw new Error('no image');
    expect(shown.image.pidsLimit).toBe(0);
    const saved = nodeToWire({ ...shown, image: { ...shown.image, readonlyRootfs: true } }, lifted.node);
    expect(saved.security).toMatchObject({ pidsLimit: 0n, readonlyRootfs: true });
    const limited = nodeToWire({ ...shown, image: { ...shown.image, pidsLimit: null } }, lifted.node);
    expect(limited.security?.pidsLimit).toBeUndefined();
  });

  it('carries why a type cannot be read, which the editor then does not offer', () => {
    const broken = create(NodeTypeSchema, {
      id: 'old_vm',
      custom: true,
      loadError: 'field kind not found',
    });
    expect(typeFromWire(broken)).toMatchObject({
      id: 'old_vm',
      name: 'old_vm',
      loadError: 'field kind not found',
    });
    expect(libraryFromWire([broken], () => DEFAULT_ICON)).toEqual([]);
  });
});

describe('nodeTypesApi', () => {
  it('never takes a built-in type for the user type of the same id', async () => {
    const node = { runtime: 'image', category: 'attack', cmd: ['run'], ui: { icon: 'Bug' } };
    management.listNodeTypes.mockResolvedValue({
      types: [
        create(NodeTypeSchema, { id: 'kali', node }),
        create(NodeTypeSchema, { id: 'kali', custom: true, revision: 'r1', loadError: 'the id is taken' }),
      ],
    });
    const { types, builtIn } = await nodeTypesApi.load();
    expect(types).toMatchObject([{ id: 'kali', revision: 'r1', loadError: 'the id is taken' }]);
    expect([...builtIn]).toEqual(['kali']);
    await nodeTypesApi.remove({ id: 'kali', revision: 'r1' });
    // A copy of the built-in type still starts from all it is, its category included.
    const seed = { ...DVWA, id: 'mine', name: 'Mine', category: '', image: EMPTY_IMAGE };
    management.listNodeTypes.mockClear();
    const created = await nodeTypesApi.create(seed, 'kali');
    expect(management.createNodeType).toHaveBeenCalledWith({
      id: 'mine',
      node: expect.objectContaining({ category: 'attack', cmd: ['run'] }) as unknown,
    });
    // The answer is the type as it was written, at its revision: the library is not read again.
    expect(created).toMatchObject({ id: 'mine', name: 'Mine', category: 'attack', revision: 'n1' });
    expect(created.image?.cmd).toEqual(['run']);
    expect(management.listNodeTypes).not.toHaveBeenCalled();
    // The next save starts from it, with what the form does not show.
    await nodeTypesApi.update({ ...created, name: 'Mine 2' });
    expect(management.updateNodeType).toHaveBeenCalledWith({
      id: 'mine',
      expectedRevision: 'n1',
      node: expect.objectContaining({ category: 'attack', cmd: ['run'] }) as unknown,
    });
  });

  it('adds a type a scenario carries as it is', async () => {
    const node = {
      runtime: 'proxy',
      category: 'attack',
      ui: { label: 'Probe' },
      protocols: [{ protocol: 'modbus_tcp', role: 'server' }],
    };
    const type = create(NodeTypeSchema, { id: 'probe', node });
    expect(await nodeTypesApi.adopt(type)).toMatchObject({ id: 'probe', name: 'Probe', revision: 'n1' });
    expect(management.createNodeType).toHaveBeenLastCalledWith({ id: 'probe', node: type.node });
    // An edit in My nodes keeps what the form does not show.
    await nodeTypesApi.update({ ...typeFromWire(type), name: 'Probe 2', revision: 'n1' });
    const calls = management.updateNodeType.mock.calls as unknown as [{ node: typeof type.node }][];
    expect(calls.at(-1)?.[0].node).toMatchObject({
      runtime: 'proxy',
      protocols: [{ protocol: 'modbus_tcp', role: 'server' }],
    });
  });

  it('reads the file of a type by its id', async () => {
    expect(await nodeTypesApi.file('mine')).toEqual({ yaml: '# by hand\n', path: '/custom/mine.yaml' });
    expect(management.getNodeTypeFile).toHaveBeenCalledWith({ id: 'mine' });
  });
});
