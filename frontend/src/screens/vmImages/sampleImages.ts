import type { ImageUser, VMImage, VMLibrary, Verdict } from './types';
import { pretend } from '../../api/pretend';

const GIB = 1024 ** 3;
const MIB = 1024 ** 2;

/** An ISO time `days` before now, so relative times read the same whenever the story runs. */
function ago(days: number): string {
  return new Date(Date.now() - days * 86_400_000).toISOString();
}

const type = (id: string): ImageUser => ({ kind: 'nodeType', id, name: id });
const scenario = (id: string, name: string, running = false): ImageUser => ({
  kind: 'scenario',
  id,
  name,
  ...(running ? { running } : {}),
});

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
    usedBy: [
      type('windows-hmi'),
      type('eng-workstation'),
      scenario('dam', 'Dam testbed', true),
      scenario('swat', 'SWaT stage 1'),
      scenario('hmi-lab', 'HMI lab'),
    ],
  },
  {
    name: 'vyos-1.4.qcow2',
    sizeBytes: 1.1 * GIB,
    format: 'qcow2',
    formatText: 'qcow2 v3',
    virtualBytes: 4 * GIB,
    usableAs: ['disk'],
    modifiedAt: ago(40),
    usedBy: [type('vyos-router'), scenario('dam', 'Dam testbed', true)],
  },
  {
    name: 'pfsense-2.7.qcow2',
    sizeBytes: 2.3 * GIB,
    format: 'qcow2',
    formatText: 'qcow2 v2',
    virtualBytes: 16 * GIB,
    usableAs: ['disk'],
    modifiedAt: ago(15),
    usedBy: [],
  },
  {
    name: 'zephyr-plc.elf',
    sizeBytes: 1.8 * MIB,
    format: 'elf',
    formatText: 'ELF 32-bit i386, multiboot',
    usableAs: ['kernel'],
    modifiedAt: ago(6),
    usedBy: [type('zephyr-plc')],
  },
  {
    name: 'rtems-rtu.exe',
    sizeBytes: 3.4 * MIB,
    format: 'elf',
    formatText: 'ELF 32-bit i386, multiboot',
    usableAs: ['kernel'],
    modifiedAt: ago(30),
    usedBy: [],
  },
  {
    name: 'firmware-update.img',
    sizeBytes: 512 * MIB,
    format: 'raw',
    formatText: 'Raw',
    usableAs: ['usb'],
    modifiedAt: ago(3),
    usedBy: [scenario('swat', 'SWaT stage 1')],
  },
  {
    name: 'debian-12-netinst.iso',
    sizeBytes: 628 * MIB,
    format: 'iso',
    formatText: 'ISO 9660',
    usableAs: ['usb'],
    problem: 'An ISO boots nothing here: attach it as a USB stick, or install it to a qcow2 disk first.',
    modifiedAt: ago(60),
    usedBy: [],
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
    usedBy: [],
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
    usedBy: [type('kali-desktop')],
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
    usedBy: [],
  },
];

/** The sample library on a 476 GiB disk with 312 GiB free, as the mockup shows it. */
export const SAMPLE_LIBRARY: VMLibrary = {
  images: SAMPLE_IMAGES,
  diskFreeBytes: 312 * GIB,
  diskTotalBytes: 476 * GIB,
  folder: '~/.heracles/vm',
  maxUploadBytes: 16 * GIB,
  kvm: true,
};

/** Nothing uploaded yet. */
export const EMPTY_LIBRARY: VMLibrary = { ...SAMPLE_LIBRARY, images: [], diskFreeBytes: 346 * GIB };

/**
 * Stand-in calls for stories, tests and demos: `library` at once, an upload that advances in ten
 * steps until its signal cancels it, and a removal that takes a moment.
 */
export function sampleImageCalls(library: VMLibrary = SAMPLE_LIBRARY) {
  return {
    load: () => Promise.resolve(library),
    /** Tells a qcow2 and a vmdk by their first bytes, and a taken name, as the backend would; any other file is raw. */
    inspect: async (file: File, name: string): Promise<Verdict> => {
      const taken = library.images.some((i) => i.name === name) && {
        nameProblem: `vm image "${name}": the library already has an image of this name`,
      };
      const b = new Uint8Array(await file.slice(0, 4).arrayBuffer());
      const magic = String.fromCharCode(...b);
      if (magic === 'QFI\xfb')
        return {
          format: 'qcow2',
          formatText: 'qcow2 v3',
          usableAs: ['disk'],
          virtualBytes: 64 * 1024 ** 3,
          ...taken,
        };
      if (magic === 'KDMV')
        return {
          format: 'vmdk',
          formatText: 'VMDK',
          usableAs: [],
          problem: 'QEMU boots only qcow2 disks here: convert this one first.',
          fix: 'convert',
          ...taken,
        };
      return { format: 'raw', formatText: 'Raw', usableAs: ['usb'], ...taken };
    },
    upload: async (_file: File, _name: string, progress: (share: number) => void, signal: AbortSignal) => {
      for (let i = 1; i <= 10; i += 1) {
        await pretend(300);
        if (signal.aborted) throw new DOMException('Cancelled', 'AbortError');
        progress(i / 10);
      }
    },
    remove: () => pretend(700),
  };
}
