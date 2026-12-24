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
