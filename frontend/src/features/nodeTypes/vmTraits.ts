import type { VmTraits } from './types';

/** Every trait at its default: what a new virtual machine starts with. */
export const DEFAULT_TRAITS: VmTraits = {
  boot: 'disk',
  kernelArgs: '',
  diskBus: 'virtio',
  display: 'serial',
  accel: 'kvm',
  cpuModel: '',
  arch: 'x86_64',
};

/** The guest kinds of older type files, before the launch traits. */
export type LegacyKind =
  'windows' | 'linux' | 'vyos' | 'pfsense' | 'opnsense' | 'mikrotik' | 'zephyr' | 'rtems';

/** The traits a legacy kind stands for, as the backend maps it on read. */
export function traitsFromKind(kind: LegacyKind): VmTraits {
  switch (kind) {
    case 'windows':
      return { ...DEFAULT_TRAITS, diskBus: 'sata', display: 'graphical' };
    case 'pfsense':
      return { ...DEFAULT_TRAITS, diskBus: 'sata' };
    case 'zephyr':
      return { ...DEFAULT_TRAITS, boot: 'kernel', arch: 'i386', accel: 'emulated' };
    case 'rtems':
      return {
        ...DEFAULT_TRAITS,
        boot: 'kernel',
        arch: 'i386',
        accel: 'emulated',
        kernelArgs: '--console=/dev/com1',
      };
    case 'linux':
    case 'vyos':
    case 'opnsense':
    case 'mikrotik':
      return DEFAULT_TRAITS;
  }
}

/** The CPU model QEMU gets when none is set: host under KVM, a generic one when emulated. */
export function defaultCpuModel(t: Pick<VmTraits, 'accel' | 'arch'>): string {
  if (t.accel === 'kvm') return 'host';
  return t.arch === 'i386' ? 'qemu32,+nx,+pae' : 'qemu64';
}

/** Why the kernel arguments are refused, or undefined when they are fine. */
export function kernelArgsError(args: string): string | undefined {
  if (args.length > 2048) return `Keep it to 2048 characters; this is ${String(args.length)}.`;
  if (!/^[\x20-\x7E]*$/.test(args))
    return 'Use printable ASCII only: no tabs, line breaks or accented letters.';
  return undefined;
}

/**
 * The traits as the file stores them: only those that differ from their defaults, under the
 * backend's names. Kernel arguments go only with kernel boot; a kernel boot keeps the default
 * disk bus, since setting one is refused.
 */
export function storedTraits(t: VmTraits): [string, string][] {
  const out: [string, string][] = [];
  if (t.boot !== DEFAULT_TRAITS.boot) out.push(['boot', t.boot]);
  if (t.boot === 'kernel' && t.kernelArgs.trim()) out.push(['kernel_args', t.kernelArgs.trim()]);
  if (t.boot === 'disk' && t.diskBus !== DEFAULT_TRAITS.diskBus) out.push(['disk_bus', t.diskBus]);
  if (t.display !== DEFAULT_TRAITS.display) out.push(['display', t.display]);
  if (t.accel !== DEFAULT_TRAITS.accel) out.push(['accel', t.accel]);
  if (t.cpuModel.trim()) out.push(['cpu_model', t.cpuModel.trim()]);
  if (t.arch !== DEFAULT_TRAITS.arch) out.push(['arch', t.arch]);
  return out;
}
