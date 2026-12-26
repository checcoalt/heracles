import { clone, create } from '@bufbuild/protobuf';
import { EMPTY_IMAGE, EMPTY_VM } from '../features/nodeTypes/defaults';
import { imageSources, trimImage, trimVm } from '../features/nodeTypes/nodeTypeForm';
import type {
  CustomNodeType,
  ImageSpec,
  NodeTypeFile,
  NodeTypeLibrary,
  VmSpec,
} from '../features/nodeTypes/types';
import { same } from './same';
import { managementClient } from './client';
import { call } from './errors';
import type { NodeType } from './generated/heracles/v1/topology_pb';
import {
  ContainerSecuritySchema,
  EgressSchema,
  ImageSourceSchema,
  NodeSchema,
  NodeTypeSchema,
  NodeUISchema,
  ResourcesSchema,
  VmSourceSchema,
  type ImageSource,
  type Node,
} from './generated/heracles/v1/topology_pb';

/** The container part of a wire node. */
export function imageFromWire(n: Node): ImageSpec {
  const src = n.image?.source;
  const sec = n.security;
  // With no image yet, the first source its runtime takes.
  const [first = 'ref'] = imageSources(n.runtime);
  return {
    ...EMPTY_IMAGE,
    wireRuntime: n.runtime,
    source: src?.case === 'build' ? 'dockerfile' : (src?.case ?? first),
    ref: src?.case === 'ref' ? src.value : '',
    dockerfile: src?.case === 'build' ? src.value.dockerfile : '',
    ...(src?.case === 'packages' && {
      base: src.value.base,
      apt: src.value.apt,
      pip: src.value.pip,
    }),
    ports: n.publishedPorts,
    binds: n.binds,
    actor: n.actor,
    egress: (n.egress?.mode ?? 'none') as ImageSpec['egress'],
    allow: n.egress?.allow ?? [],
    cpu: n.resources?.cpu ? String(n.resources.cpu) : '',
    memoryMib: n.resources && n.resources.memoryMib > 0 ? n.resources.memoryMib : null,
    cpuset: n.resources?.cpuset ?? '',
    readonlyRootfs: sec?.readonlyRootfs ?? false,
    capAdd: sec?.capAdd ?? [],
    user: sec?.user ?? '',
    pidsLimit: sec?.pidsLimit === undefined ? null : Number(sec.pidsLimit),
    cmd: n.cmd,
    env: n.env,
  };
}

/** The virtual machine part of a wire node; an unset trait reads as its default. */
export function vmFromWire(n: Node): VmSpec {
  const v = n.vm;
  if (!v) return EMPTY_VM;
  return {
    disk: v.disk,
    firmware: (v.firmware || EMPTY_VM.firmware) as VmSpec['firmware'],
    nic: v.nic || EMPTY_VM.nic,
    usbImage: v.usbImage,
    cpu: v.cpu || EMPTY_VM.cpu,
    memoryMib: v.memoryMib || EMPTY_VM.memoryMib,
    readyPort: v.readyPort,
    boot: (v.boot || EMPTY_VM.boot) as VmSpec['boot'],
    kernelArgs: v.kernelArgs,
    diskBus: (v.diskBus || EMPTY_VM.diskBus) as VmSpec['diskBus'],
    display: (v.display || EMPTY_VM.display) as VmSpec['display'],
    accel: (v.accel || EMPTY_VM.accel) as VmSpec['accel'],
    cpuModel: v.cpuModel,
    arch: (v.arch || EMPTY_VM.arch) as VmSpec['arch'],
  };
}

/** A library type as the My nodes pages show and edit it. */
export function typeFromWire(t: NodeType): CustomNodeType {
  const n = t.node ?? create(NodeSchema);
  const vm = n.runtime === 'vm';
  return {
    id: t.id,
    // An empty label reads as the id, as an unset one does.
    // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing
    name: n.ui?.label || t.id,
    description: n.ui?.description ?? '',
    icon: n.ui?.icon ?? '',
    category: n.category,
    runtime: vm ? 'vm' : 'image',
    url: n.url,
    resolver: n.resolver,
    ...(vm ? { vm: vmFromWire(n) } : { image: imageFromWire(n) }),
    revision: t.revision,
    ...(t.loadError && { loadError: t.loadError }),
  };
}

/** The image a container part asks for; undefined when it adds nothing to the one of Heracles. */
function imageToWire(i: ImageSpec): ImageSource | undefined {
  if (i.source === 'ref') return create(ImageSourceSchema, { source: { case: 'ref', value: i.ref } });
  if (i.source === 'dockerfile')
    return create(ImageSourceSchema, { source: { case: 'build', value: { dockerfile: i.dockerfile } } });
  if (i.apt.length + i.pip.length === 0) return undefined;
  const value = { base: i.base, apt: [...i.apt], pip: [...i.pip] };
  return create(ImageSourceSchema, { source: { case: 'packages', value } });
}

/**
 * Writes a container part onto `n`, setting only what differs from how `n` reads: the form shows
 * some settings in a simpler form, and the rest of the node stays as it came.
 */
export function writeImage(n: Node, part: ImageSpec): void {
  const was = trimImage(imageFromWire(n));
  const i = trimImage(part);
  const edited = (...keys: (keyof ImageSpec)[]) => keys.some((k) => !same(was[k], i[k]));
  if (edited('source', 'ref', 'dockerfile', 'base', 'apt', 'pip')) {
    const image = imageToWire(i);
    if (image) n.image = image;
    else delete n.image;
  }
  if (edited('ports')) n.publishedPorts = [...i.ports];
  if (edited('binds')) n.binds = [...i.binds];
  if (edited('cmd')) n.cmd = [...i.cmd];
  if (edited('env')) n.env = [...i.env];
  n.actor = i.actor;
  // An actor reaches only its model proxy: it has no egress of its own.
  if (i.actor) delete n.egress;
  else if (edited('egress', 'allow'))
    n.egress = create(EgressSchema, { mode: i.egress, allow: [...i.allow] });
  if (edited('cpu', 'memoryMib', 'cpuset'))
    n.resources = create(ResourcesSchema, {
      cpu: Number(i.cpu) || 0,
      memoryMib: i.memoryMib ?? 0,
      cpuset: i.cpuset,
    });
  if (edited('user', 'readonlyRootfs', 'pidsLimit', 'capAdd')) {
    n.security ??= create(ContainerSecuritySchema);
    n.security.user = i.user;
    n.security.readonlyRootfs = i.readonlyRootfs;
    if (i.pidsLimit === null) delete n.security.pidsLimit;
    else n.security.pidsLimit = BigInt(i.pidsLimit);
    n.security.capAdd = [...i.capAdd];
  }
}

/** Writes a virtual machine part onto `n`, unless it is how `n` already reads. */
export function writeVm(n: Node, part: VmSpec): void {
  const v = trimVm(part);
  if (n.vm && same(trimVm(vmFromWire(n)), v)) return;
  n.vm = create(VmSourceSchema, {
    disk: v.disk,
    cpu: v.cpu,
    memoryMib: v.memoryMib,
    firmware: v.firmware,
    nic: v.nic,
    readyPort: v.readyPort,
    usbImage: v.usbImage,
    boot: v.boot,
    kernelArgs: v.kernelArgs,
    diskBus: v.diskBus,
    display: v.display,
    accel: v.accel,
    cpuModel: v.cpuModel,
    arch: v.arch,
    // The form has no field for it: a guest that boots a kernel keeps the initrd it came with.
    initrd: v.boot === 'kernel' ? (n.vm?.initrd ?? '') : '',
  });
}

/**
 * The wire node of an edited type. It starts from the node the backend last sent (`base`), so what
 * the page does not edit (its runtime, protocols) is sent back as it was.
 */
export function nodeToWire(t: CustomNodeType, base?: Node): Node {
  const n = base ? clone(NodeSchema, base) : create(NodeSchema, { runtime: t.runtime });
  n.ui = create(NodeUISchema, { icon: t.icon, label: t.name, description: t.description });
  n.category = t.category;
  n.url = t.url;
  n.resolver = t.resolver;
  if (t.runtime === 'vm') writeVm(n, t.vm ?? EMPTY_VM);
  else writeImage(n, t.image ?? EMPTY_IMAGE);
  return n;
}

// The wire node of each type as last listed or written, so a save sends back what the page does not edit.
const listed = new Map<string, Node>();

/** The calls of the My nodes pages: the user's own types, read and written by id. */
export const nodeTypesApi = {
  /** Lists the custom types, and the ids of the built-in ones, which are not editable. */
  load: (): Promise<NodeTypeLibrary> =>
    call(async () => {
      const { types } = await managementClient.listNodeTypes({});
      listed.clear();
      for (const t of types) if (t.node) listed.set(t.id, t.node);
      return {
        types: types.filter((t) => t.custom).map(typeFromWire),
        builtIn: new Set(types.filter((t) => !t.custom).map((t) => t.id)),
      };
    }),
  /** Creates a type; `from` names the type it copies, for what the page does not edit. */
  create: (t: CustomNodeType, from?: string): Promise<CustomNodeType> =>
    call(async () => {
      const base = from === undefined ? undefined : listed.get(from);
      // Duplicating a built-in type starts from its full wire definition and only changes its name.
      const node =
        base && t.runtime === 'image' && t.image?.source === 'ref' && !t.image.ref
          ? (() => {
              const copy = clone(NodeSchema, base);
              copy.ui = {
                $typeName: 'heracles.v1.NodeUI',
                icon: copy.ui?.icon ?? t.icon,
                label: t.name,
                description: copy.ui?.description ?? t.description,
              };
              return copy;
            })()
          : nodeToWire(t, base);
      return nodeTypesApi.adopt({ id: t.id, node });
    }),
  /** Creates a type of `node` as it is, such as one a scenario carries. */
  adopt: ({ id, node }: Pick<NodeType, 'id' | 'node'>): Promise<CustomNodeType> =>
    call(async () => {
      const { revision } = await managementClient.createNodeType({ id, node });
      if (node) listed.set(id, node);
      return typeFromWire(create(NodeTypeSchema, { id, node, revision }));
    }),
  /** Saves a type at the revision it was read at; a newer one on disk rejects as a conflict. */
  update: (t: CustomNodeType): Promise<CustomNodeType> =>
    call(async () => {
      const node = nodeToWire(t, listed.get(t.id));
      const { revision } = await managementClient.updateNodeType({
        id: t.id,
        node,
        expectedRevision: t.revision,
      });
      listed.set(t.id, node);
      return { ...t, revision };
    }),
  /** Deletes a type at the revision it was read at. */
  remove: (t: Pick<CustomNodeType, 'id' | 'revision'>): Promise<void> =>
    call(async () => {
      await managementClient.deleteNodeType({ id: t.id, expectedRevision: t.revision });
    }),
  /** The type's file as it is on disk. */
  file: (id: string): Promise<NodeTypeFile> =>
    call(async () => {
      const { yaml, path } = await managementClient.getNodeTypeFile({ id });
      return { yaml, path };
    }),
};
