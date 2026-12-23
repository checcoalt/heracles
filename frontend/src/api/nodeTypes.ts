import { clone, create } from '@bufbuild/protobuf';
import { EMPTY_IMAGE, EMPTY_VM } from '../features/nodeTypes/defaults';
import type { CustomNodeType, ImageSpec, NodeTypeLibrary, VmSpec } from '../features/nodeTypes/types';
import { managementClient } from './client';
import { call } from './errors';
import type { NodeType } from './generated/heracles/v1/management_pb';
import {
  Capability,
  ContainerSecuritySchema,
  EgressMode,
  EgressSchema,
  Firmware,
  NodeSchema,
  ResourcesSchema,
  Runtime,
  VmAccel,
  VmArch,
  VmBoot,
  VmDiskBus,
  VmDisplay,
  type Node,
} from './generated/heracles/v1/topology_pb';

/** The library folder the user's own types live in: only these can be edited. */
export const CUSTOM_CATEGORY = 'custom';

const EGRESS = {
  none: EgressMode.NONE,
  internet: EgressMode.INTERNET,
  allowlist: EgressMode.ALLOWLIST,
} as const;
const BOOT = { disk: VmBoot.DISK, kernel: VmBoot.KERNEL } as const;
const DISK_BUS = { virtio: VmDiskBus.VIRTIO, sata: VmDiskBus.SATA } as const;
const DISPLAY = { serial: VmDisplay.SERIAL, graphical: VmDisplay.GRAPHICAL } as const;
const ACCEL = { kvm: VmAccel.KVM, emulated: VmAccel.EMULATED } as const;
const ARCH = { x86_64: VmArch.X86_64, i386: VmArch.I386 } as const;
const FIRMWARE = { uefi: Firmware.UEFI, bios: Firmware.BIOS } as const;

/** The name of a wire enum value in a table above; the fallback when the wire leaves it unset. */
function nameOf<K extends string>(table: Readonly<Record<K, number>>, value: number, fallback: K): K {
  return (Object.keys(table) as K[]).find((k) => table[k] === value) ?? fallback;
}

/** The container part of a wire node. */
function imageFromWire(n: Node): ImageSpec {
  const src = n.image?.source;
  const sec = n.security;
  return {
    ...EMPTY_IMAGE,
    source: src?.case === 'build' ? 'dockerfile' : src?.case === 'packages' ? 'packages' : 'ref',
    ref: src?.case === 'ref' ? src.value : '',
    dockerfile: src?.case === 'build' ? src.value.dockerfile : '',
    ...(src?.case === 'packages' && {
      packages: { base: src.value.base, list: [...src.value.apt, ...src.value.pip] },
    }),
    ports: n.publishedPorts,
    mounts: n.binds,
    actor: n.actor,
    egress: nameOf(EGRESS, n.egress?.mode ?? 0, 'none'),
    allow: n.egress?.allow ?? [],
    cpu: n.resources?.cpu ? String(n.resources.cpu) : '',
    memoryMib: n.resources && n.resources.memoryMib > 0 ? n.resources.memoryMib : null,
    cpuset: n.resources?.cpuset ?? '',
    readonlyRootfs: sec?.readonlyRootfs ?? false,
    capAdd: (sec?.capAdd ?? []).map((c) => Capability[c]),
    user: sec?.user ?? '',
    pidsLimit: sec && sec.pidsLimit > 0n ? Number(sec.pidsLimit) : null,
    cmd: n.cmd,
    env: n.env,
  };
}

/** The virtual machine part of a wire node; an unset trait reads as its default. */
function vmFromWire(n: Node): VmSpec {
  const v = n.vm;
  if (!v) return EMPTY_VM;
  return {
    disk: v.disk,
    firmware: nameOf(FIRMWARE, v.firmware, EMPTY_VM.firmware),
    nic: v.nic || EMPTY_VM.nic,
    usbImage: v.usbImage,
    cpu: v.cpu || EMPTY_VM.cpu,
    memoryMib: v.memoryMib || EMPTY_VM.memoryMib,
    readyPort: v.readyPort,
    boot: nameOf(BOOT, v.boot, EMPTY_VM.boot),
    kernelArgs: v.kernelArgs,
    diskBus: nameOf(DISK_BUS, v.diskBus, EMPTY_VM.diskBus),
    display: nameOf(DISPLAY, v.display, EMPTY_VM.display),
    accel: nameOf(ACCEL, v.accel, EMPTY_VM.accel),
    cpuModel: v.cpuModel,
    arch: nameOf(ARCH, v.arch, EMPTY_VM.arch),
  };
}

/** A library type as the My nodes pages show and edit it. */
export function typeFromWire(t: NodeType): CustomNodeType {
  const n = t.node ?? create(NodeSchema);
  const vm = n.runtime === Runtime.VM;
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
  };
}

/**
 * The wire node of an edited type. It starts from the node the backend last sent (`base`), so what
 * the page does not edit (protocols, seed files, a package list) is sent back as it was.
 */
export function nodeToWire(t: CustomNodeType, base?: Node): Node {
  const n = base ? clone(NodeSchema, base) : create(NodeSchema);
  n.ui = { $typeName: 'heracles.v1.NodeUI', icon: t.icon, label: t.name, description: t.description };
  n.category = t.category;
  n.url = t.url;
  n.resolver = t.resolver;
  if (t.runtime === 'vm') {
    const v = t.vm ?? EMPTY_VM;
    n.runtime = Runtime.VM;
    n.vm = {
      $typeName: 'heracles.v1.VmSource',
      disk: v.disk,
      cpu: v.cpu,
      memoryMib: v.memoryMib,
      firmware: FIRMWARE[v.firmware],
      nic: v.nic,
      readyPort: v.readyPort,
      usbImage: v.usbImage,
      boot: BOOT[v.boot],
      kernelArgs: v.kernelArgs,
      diskBus: DISK_BUS[v.diskBus],
      display: DISPLAY[v.display],
      accel: ACCEL[v.accel],
      cpuModel: v.cpuModel,
      arch: ARCH[v.arch],
      // The page has no field for it yet: a type keeps the initrd it came with.
      initrd: base?.vm?.initrd ?? '',
    };
    return n;
  }
  const i = t.image ?? EMPTY_IMAGE;
  n.runtime = Runtime.IMAGE;
  // A package list is read-only here: the node keeps the one it came with.
  if (i.source !== 'packages')
    n.image = create(NodeSchema, {
      image:
        i.source === 'dockerfile'
          ? { source: { case: 'build', value: { dockerfile: i.dockerfile } } }
          : { source: { case: 'ref', value: i.ref } },
    }).image;
  n.publishedPorts = [...i.ports];
  n.binds = [...i.mounts];
  n.actor = i.actor;
  n.cmd = [...i.cmd];
  n.env = [...i.env];
  n.egress = create(EgressSchema, {
    mode: EGRESS[i.egress],
    allow: i.egress === 'allowlist' ? [...i.allow] : [],
  });
  n.resources = create(ResourcesSchema, {
    cpu: Number(i.cpu) || 0,
    memoryMib: i.memoryMib ?? 0,
    cpuset: i.cpuset,
  });
  // The options the page has no control for (security_opt, userns) stay as they came.
  const security = n.security ?? create(ContainerSecuritySchema);
  security.user = i.user;
  security.readonlyRootfs = i.readonlyRootfs;
  security.pidsLimit = BigInt(i.pidsLimit ?? 0);
  security.capAdd = i.capAdd.flatMap((c) =>
    c in Capability ? [Capability[c as keyof typeof Capability]] : [],
  );
  n.security = security;
  return n;
}

// The wire node of each type as last listed, so a save sends back what the page does not edit.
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
        types: types.filter((t) => t.category === CUSTOM_CATEGORY).map(typeFromWire),
        builtIn: new Set(types.filter((t) => t.category !== CUSTOM_CATEGORY).map((t) => t.id)),
      };
    }),
  /** Creates a type; `from` names the type it copies, for what the page does not edit. */
  create: (t: CustomNodeType, from?: string): Promise<CustomNodeType> =>
    call(async () => {
      const base = from === undefined ? undefined : listed.get(from);
      // Duplicating a built-in type starts from its full wire definition and only changes name/category.
      const node =
        base && t.runtime === 'image' && t.image?.source === 'ref' && !t.image.ref
          ? (() => {
              const copy = clone(NodeSchema, base);
              copy.category = CUSTOM_CATEGORY;
              copy.ui = {
                $typeName: 'heracles.v1.NodeUI',
                icon: copy.ui?.icon ?? t.icon,
                label: t.name,
                description: copy.ui?.description ?? t.description,
              };
              return copy;
            })()
          : nodeToWire(t, base);
      await managementClient.createNodeType({ id: t.id, node });
      // The answer has no revision: the listing gives the one the next save must carry.
      const created = (await nodeTypesApi.load()).types.find((x) => x.id === t.id);
      return created ?? { ...t, revision: '' };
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
      listed.delete(t.id);
    }),
  /** The YAML the type would be saved as, as the backend writes it. */
  render: (t: CustomNodeType): Promise<string> =>
    call(async () => {
      const node = nodeToWire(t, listed.get(t.id));
      return (await managementClient.renderNodeType({ id: t.id, node })).yaml;
    }),
};
