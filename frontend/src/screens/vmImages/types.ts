/** What a vm node can do with a file: boot it as its disk, load it as a kernel, attach it as a USB stick. */
export type Role = 'disk' | 'kernel' | 'usb';

/** The file's format as read from its first bytes, not from its name. */
export type ImageFormat =
  'qcow2' | 'elf' | 'iso' | 'raw' | 'vmdk' | 'vdi' | 'vhdx' | 'gzip' | 'xz' | 'zstd' | 'linux' | 'unknown';

/** What fixes a file a role cannot use: convert to qcow2, flatten a backing chain, or decompress. */
export type Fix = 'convert' | 'flatten' | 'decompress';

/** What the backend says of a file from its first bytes, before or after it is uploaded. */
export interface Verdict {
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
}

/** One file of the VM images library. */
export interface VMImage extends Verdict {
  name: string;
  sizeBytes: number;
  /** Heracles could not read the file at all (permissions, I/O). */
  unreadable?: boolean;
  modifiedAt: string;
}

/** A node type or scenario that uses images of the library, or that could not be read. */
export interface ImageUser {
  kind: 'nodeType' | 'scenario';
  id: string;
  name: string;
  /** The images it names as disk, kernel, USB image or initial ramdisk. */
  images: readonly string[];
  /** Why it could not be read: what it uses is not known. */
  loadError?: string;
  /** A scenario that runs now: deleting its disk breaks the run on its next restart. */
  running?: boolean;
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
}

/** How much of a file the backend reads to tell its format; the upload preview sends as much. */
export const HEADER_BYTES = 64 * 1024;
