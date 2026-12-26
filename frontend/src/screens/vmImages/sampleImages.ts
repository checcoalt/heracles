import type { CheckResult } from '../../features/diagnostics/types';
import type { ImageUser, VMImage, VMLibrary, Verdict } from './types';
import { pretend } from '../../api/pretend';
import { createUploads } from './uploads';

const GIB = 1024 ** 3;
const MIB = 1024 ** 2;

/** An ISO time `days` before now, so relative times read the same whenever the story runs. */
function ago(days: number): string {
  return new Date(Date.now() - days * 86_400_000).toISOString();
}

const type = (id: string, ...images: string[]): ImageUser => ({ kind: 'nodeType', id, name: id, images });
const scenario = (id: string, name: string, images: string[], running = false): ImageUser => ({
  kind: 'scenario',
  id,
  name,
  images,
  ...(running ? { running } : {}),
});

/** Who uses the sample images. */
export const SAMPLE_USERS: readonly ImageUser[] = [
  type('eng-workstation', 'windows10-hmi.qcow2'),
  type('kali-desktop', 'kali-overlay.qcow2'),
  type('vyos-router', 'vyos-1.4.qcow2'),
  type('windows-hmi', 'windows10-hmi.qcow2'),
  type('zephyr-plc', 'zephyr-plc.elf'),
  scenario('dam', 'Dam testbed', ['windows10-hmi.qcow2', 'vyos-1.4.qcow2'], true),
  scenario('hmi-lab', 'HMI lab', ['windows10-hmi.qcow2']),
  scenario('swat', 'SWaT stage 1', ['windows10-hmi.qcow2', 'firmware-update.img']),
];

/** A library of every kind: disks, kernels, USB images and three files that need work. */
export const SAMPLE_IMAGES: readonly VMImage[] = [
  {
    name: 'windows10-hmi.qcow2',
    sizeBytes: 21.4 * GIB,
    format: 'qcow2',
    formatText: 'qcow2 v3',
    virtualBytes: 64 * GIB,
    usableAs: ['disk'],
    modifiedAt: ago(92),
  },
  {
    name: 'vyos-1.4.qcow2',
    sizeBytes: 1.1 * GIB,
    format: 'qcow2',
    formatText: 'qcow2 v3',
    virtualBytes: 4 * GIB,
    usableAs: ['disk'],
    modifiedAt: ago(40),
  },
  {
    name: 'pfsense-2.7.qcow2',
    sizeBytes: 2.3 * GIB,
    format: 'qcow2',
    formatText: 'qcow2 v2',
    virtualBytes: 16 * GIB,
    usableAs: ['disk'],
    modifiedAt: ago(15),
  },
  {
    name: 'zephyr-plc.elf',
    sizeBytes: 1.8 * MIB,
    format: 'elf',
    formatText: 'ELF 32-bit i386, multiboot',
    usableAs: ['kernel'],
    modifiedAt: ago(6),
  },
  {
    name: 'rtems-rtu.exe',
    sizeBytes: 3.4 * MIB,
    format: 'elf',
    formatText: 'ELF 32-bit i386, multiboot',
    usableAs: ['kernel'],
    modifiedAt: ago(30),
  },
  {
    name: 'firmware-update.img',
    sizeBytes: 512 * MIB,
    format: 'raw',
    formatText: 'Raw',
    usableAs: ['usb'],
    modifiedAt: ago(3),
  },
  {
    name: 'debian-12-netinst.iso',
    sizeBytes: 628 * MIB,
    format: 'iso',
    formatText: 'ISO 9660',
    usableAs: ['usb'],
    problem: 'An ISO boots nothing here: attach it as a USB stick, or install it to a qcow2 disk first.',
    modifiedAt: ago(60),
  },
  {
    name: 'opnsense-24.7.vmdk',
    sizeBytes: 3.2 * GIB,
    format: 'vmdk',
    formatText: 'VMware disk (vmdk)',
    usableAs: [],
    problem: 'VMware disk (vmdk) is not a format QEMU boots here. Convert it to qcow2.',
    fix: 'convert',
    modifiedAt: ago(1),
  },
  {
    name: 'kali-overlay.qcow2',
    sizeBytes: 1.3 * GIB,
    format: 'qcow2',
    formatText: 'qcow2 v3',
    virtualBytes: 80 * GIB,
    usableAs: [],
    problem: 'It depends on a backing file. Flatten it into one file with qemu-img convert.',
    fix: 'flatten',
    modifiedAt: ago(20),
  },
  {
    name: 'mikrotik-chr-7.15.img.xz',
    sizeBytes: 2.4 * GIB,
    format: 'xz',
    formatText: 'xz',
    usableAs: [],
    problem: 'Compressed (xz). Decompress it, then upload the file inside.',
    fix: 'decompress',
    modifiedAt: ago(2),
  },
];

/** The sample library on a 476 GiB disk with 312 GiB free, as the mockup shows it. */
export const SAMPLE_LIBRARY: VMLibrary = {
  images: SAMPLE_IMAGES,
  diskFreeBytes: 312 * GIB,
  diskTotalBytes: 476 * GIB,
  folder: '~/.heracles/vm',
  maxUploadBytes: 16 * GIB,
};

/** Nothing uploaded yet. */
export const EMPTY_LIBRARY: VMLibrary = { ...SAMPLE_LIBRARY, images: [], diskFreeBytes: 346 * GIB };

/** The check on KVM of a host that has it. */
export const KVM_FOUND: CheckResult = {
  id: 'kvm',
  label: 'Virtualization (/dev/kvm)',
  status: 'ok',
  fixHint: '',
  scope: 'KVM-accelerated vm nodes',
  detail: '/dev/kvm is present where the Docker daemon runs',
};

/**
 * Stand-in calls for stories, tests and demos: `library` at once, an upload that advances in ten
 * steps until its signal cancels it, and a removal that takes a moment.
 */
export function sampleImageCalls(library: VMLibrary = SAMPLE_LIBRARY) {
  return {
    uploads: createUploads(),
    load: () => Promise.resolve(library),
    loadUsers: () => Promise.resolve(SAMPLE_USERS),
    checkKvm: () => Promise.resolve(KVM_FOUND),
    /** Tells a qcow2 and a vmdk by their first bytes, as the backend would; any other file is raw. */
    inspect: async (file: File): Promise<Verdict> => {
      const b = new Uint8Array(await file.slice(0, 4).arrayBuffer());
      const magic = String.fromCharCode(...b);
      if (magic === 'QFI\xfb')
        return { format: 'qcow2', formatText: 'qcow2 v3', usableAs: ['disk'], virtualBytes: 64 * GIB };
      if (magic === 'KDMV')
        return {
          format: 'vmdk',
          formatText: 'VMDK',
          usableAs: [],
          problem: 'QEMU boots only qcow2 disks here: convert this one first.',
          fix: 'convert',
        };
      return { format: 'raw', formatText: 'Raw', usableAs: ['usb'] };
    },
    /** Refuses a taken name, as the backend would. */
    upload: async (_file: File, name: string) => {
      await pretend(100);
      if (library.images.some((i) => i.name === name))
        throw new Error(`vm image "${name}": the library already has an image of this name`);
      return async (progress: (share: number) => void, signal: AbortSignal) => {
        for (let i = 1; i <= 10; i += 1) {
          await pretend(300);
          if (signal.aborted) throw new DOMException('Cancelled', 'AbortError');
          progress(i / 10);
        }
      };
    },
    remove: () => pretend(700),
  };
}
