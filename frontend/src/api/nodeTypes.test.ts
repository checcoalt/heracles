import { create } from '@bufbuild/protobuf';
import { describe, expect, it, vi } from 'vitest';
import { EMPTY_IMAGE, EMPTY_VM } from '../features/nodeTypes/defaults';
import type { CustomNodeType } from '../features/nodeTypes/types';
import { NodeTypeSchema } from './generated/heracles/v1/topology_pb';
import { Capability, EgressMode, Runtime, VmBoot } from './generated/heracles/v1/topology_pb';
import { DEFAULT_ICON } from '../icons/namedIcon';

const management = vi.hoisted(() => ({
  listNodeTypes: vi.fn(),
  createNodeType: vi.fn(() => Promise.resolve({})),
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
  url: 'http://{ip}:80',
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
    expect(node.runtime).toBe(Runtime.IMAGE);
    expect(node.egress?.mode).toBe(EgressMode.ALLOWLIST);
    expect(node.security?.capAdd).toEqual([Capability.NET_ADMIN]);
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
    expect(node.vm?.boot).toBe(VmBoot.KERNEL);
    expect(typeFromWire(create(NodeTypeSchema, { id: 'dvwa', node, revision: 'r1' }))).toEqual(vm);
    const bare = typeFromWire(
      create(NodeTypeSchema, { id: 'x', node: { runtime: Runtime.VM, vm: { disk: 'd.qcow2' } } }),
    );
    expect(bare.vm).toEqual({ ...EMPTY_VM, disk: 'd.qcow2' });
    expect(bare.name).toBe('x');
  });

  it('send back what the page does not edit, and keep a package list as it came', () => {
    const base = create(NodeTypeSchema, {
      id: 'kali',
      node: {
        runtime: Runtime.IMAGE,
        image: {
          source: {
            case: 'packages',
            value: { base: 'kalilinux/kali-rolling', apt: ['nmap'], pip: ['scapy'] },
          },
        },
        protocols: [{}],
        security: { usernsMode: 'host' },
      },
    });
    const shown = typeFromWire(base);
    expect(shown.image?.source).toBe('packages');
    expect(shown.image?.packages).toEqual({ base: 'kalilinux/kali-rolling', list: ['nmap', 'scapy'] });
    const node = nodeToWire({ ...shown, name: 'Kali 2' }, base.node);
    expect(node.ui?.label).toBe('Kali 2');
    expect(node.image?.source.case).toBe('packages');
    expect(node.protocols).toHaveLength(1);
    expect(node.security?.usernsMode).toBe('host');
  });

  it('keep the runtime of a type the form shows as a container, and set only what was edited', () => {
    const type = create(NodeTypeSchema, { id: 'px', node: { runtime: Runtime.PROXY } });
    const saved = nodeToWire(typeFromWire(type), type.node);
    expect(saved.runtime).toBe(Runtime.PROXY);
    // A proxy with an egress is refused.
    expect(saved.egress).toBeUndefined();
    expect(saved.security).toBeUndefined();
  });

  it('writes no process cap, and leaves one lifted in the file as it is', () => {
    const node = nodeToWire(DVWA);
    if (DVWA.image)
      expect(
        nodeToWire({ ...DVWA, image: { ...DVWA.image, pidsLimit: null } }, node).security?.pidsLimit,
      ).toBeUndefined();
    const lifted = create(NodeTypeSchema, {
      id: 'x',
      node: { runtime: Runtime.IMAGE, security: { pidsLimit: 0n } },
    });
    const shown = typeFromWire(lifted);
    if (!shown.image) throw new Error('no image');
    const saved = nodeToWire({ ...shown, image: { ...shown.image, readonlyRootfs: true } }, lifted.node);
    expect(saved.security).toMatchObject({ pidsLimit: 0n, readonlyRootfs: true });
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
    const node = { runtime: Runtime.IMAGE, category: 'attack', cmd: ['run'], ui: { icon: 'Bug' } };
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
    await nodeTypesApi.create(seed, 'kali');
    expect(management.createNodeType).toHaveBeenCalledWith({
      id: 'mine',
      node: expect.objectContaining({ category: 'attack', cmd: ['run'] }) as unknown,
    });
  });
});
