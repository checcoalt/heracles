import type { Node } from '../../api/generated/heracles/v1/topology_pb';

/** How a custom node type runs: a container from an image, or a QEMU guest. */
export type Runtime = 'image' | 'vm';

/** Where a container image comes from: a registry, a Dockerfile, or packages added to a base image. */
export type ImageSource = 'ref' | 'dockerfile' | 'packages';

/** Outbound access beyond the simulation. */
export type Egress = 'none' | 'internet' | 'allowlist';

/**
 * How QEMU launches the guest, as the backend names the traits. A save writes only the traits
 * that differ from their defaults (the first value of each).
 */
export interface VmTraits {
  /** disk (default): boot the disk; kernel: load the file as a kernel, with no disk. */
  boot: 'disk' | 'kernel';
  /** The kernel command line, only with kernel boot: printable ASCII, at most 2048 characters. */
  kernelArgs: string;
  /** The disk controller; a kernel boot has no disk, so it keeps the default. */
  diskBus: 'virtio' | 'sata';
  display: 'serial' | 'graphical';
  accel: 'kvm' | 'emulated';
  /** Empty for the default of the accel and arch (see defaultCpuModel). */
  cpuModel: string;
  arch: 'x86_64' | 'i386';
}

/** The container part of a type. */
export interface ImageSpec {
  /** The runtime the backend gives the node, which says what sources it takes (see imageSources). */
  wireRuntime: string;
  source: ImageSource;
  /** A registry reference, for `ref`. */
  ref: string;
  /** The Dockerfile text, for `dockerfile`. */
  dockerfile: string;
  /** For `packages`: the image they are added to, empty for the one of Heracles, and what is installed. */
  base: string;
  apt: readonly string[];
  pip: readonly string[];
  ports: readonly string[];
  /** Files and folders the container gets: "files/app.conf:/etc/app.conf:copy", "/srv/data:/data:rw". */
  binds: readonly string[];
  actor: boolean;
  egress: Egress;
  allow: readonly string[];
  /** CPU cores as typed, such as "1.5"; empty for no limit. */
  cpu: string;
  memoryMib: number | null;
  cpuset: string;
  readonlyRootfs: boolean;
  capAdd: readonly string[];
  user: string;
  pidsLimit: number | null;
  cmd: readonly string[];
  env: readonly string[];
}

/** The virtual machine part of a type. */
export interface VmSpec extends VmTraits {
  /** A disk file from VM images; with kernel boot, the kernel file. */
  disk: string;
  firmware: 'uefi' | 'bios';
  nic: string;
  /** A USB image attached at boot; empty for none. */
  usbImage: string;
  cpu: number;
  memoryMib: number;
  /** The TCP port that says the guest is up; 0 waits for its DHCP lease. */
  readyPort: number;
}

/**
 * What the forms of a type and of a placed node edit. It holds both an image and a vm part, so nothing
 * typed is lost while the form is open; only the part of its runtime is saved.
 */
export interface Draft {
  id: string;
  name: string;
  description: string;
  /** A Lucide icon name; empty for the default. */
  icon: string;
  /** What it does (network, control...): its color and its place in the canvas palette; empty for none. */
  category: string;
  runtime: Runtime;
  resolver: string;
  image: ImageSpec;
  vm: VmSpec;
}

/** A node type of the library as the My nodes pages show and edit it. */
export interface CustomNodeType extends Draft {
  /** The node as the backend sent it: a save, or a copy, keeps what the form does not show. */
  wire: Node;
  /** Changes on every save; a save against an older one is refused. */
  revision: string;
  /** Why it cannot be used: the type can only be deleted, or its file corrected. */
  loadError?: string;
}

/** The file of a type as it is on disk. */
export interface NodeTypeFile {
  yaml: string;
  path: string;
}

/** The node types as the backend lists them: the user's own, and the built-in ones, which are not editable. */
export interface NodeTypeLibrary {
  types: readonly CustomNodeType[];
  builtIn: readonly CustomNodeType[];
}
