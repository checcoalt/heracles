/** What a vm node can do with a file: boot it as its disk, load it as a kernel, attach it as a USB stick. */
export type Role = 'disk' | 'kernel' | 'usb';

/** The file's format as read from its first bytes, not from its name. */
export type ImageFormat =
  'qcow2' | 'elf' | 'iso' | 'raw' | 'vmdk' | 'vdi' | 'vhdx' | 'gzip' | 'xz' | 'zstd' | 'unknown';

/** What fixes a file a role cannot use: convert to qcow2, flatten a backing chain, or decompress. */
export type Fix = 'convert' | 'flatten' | 'decompress';

/** A node type or scenario that names the image as its disk or USB image. */
export interface ImageUser {
  kind: 'nodeType' | 'scenario';
  id: string;
  name: string;
  /** A scenario that runs now: deleting its disk breaks the run on its next restart. */
  running?: boolean;
}

/** One file of the VM images library (planned API fields beyond name and size). */
export interface VMImage {
  name: string;
  sizeBytes: number;
  format: ImageFormat;
  /** "qcow2 v3", "ELF 32-bit i386, multiboot". */
  formatText: string;
  /** The guest's disk size, for qcow2. */
  virtualBytes?: number;
  /** The roles it can fill; empty when none. */
  usableAs: readonly Role[];
  /** Why no role or a role is missing, with the remedy; unset when nothing needs saying. */
  problem?: string;
  /** What fixes it, when a command can. */
  fix?: Fix;
  /** Heracles could not read the file at all (permissions, I/O). */
  unreadable?: boolean;
  modifiedAt: string;
  usedBy: readonly ImageUser[];
}

/** The library and the disk it lives on. */
export interface VMLibrary {
  images: readonly VMImage[];
  /** The disk that holds the library: free and total bytes. */
  diskFreeBytes: number;
  diskTotalBytes: number;
  /** Where the library lives on the host, for the commands the page shows. */
  folder: string;
  /** The largest upload the server accepts (management.vm_image_max_bytes). */
  maxUploadBytes: number;
  /** False when the host has no usable /dev/kvm: only a node with accel: emulated starts. */
  kvm: boolean;
}

/** How much of a file the backend reads to tell its format; the upload preview sends as much. */
export const HEADER_BYTES = 64 * 1024;

/** What the backend says of a file from its first bytes, before or after it is uploaded. */
export interface Verdict {
  format: ImageFormat;
  formatText: string;
  usableAs: readonly Role[];
  /** Why it cannot fill a role, with the remedy. */
  problem?: string;
  /** What fixes it, when a command can. */
  fix?: Fix;
  virtualBytes?: number;
  /** Why the library cannot take it under the name asked about: not a file name, or taken. */
  nameProblem?: string;
}
