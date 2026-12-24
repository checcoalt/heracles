import { describe, expect, it } from 'vitest';
import { defaultCpuModel, kernelArgsError } from './vmTraits';

describe('VM launch traits', () => {
  it('gives the default CPU model of the accel and arch', () => {
    expect(defaultCpuModel({ accel: 'kvm', arch: 'i386' })).toBe('host');
    expect(defaultCpuModel({ accel: 'emulated', arch: 'i386' })).toBe('qemu32,+nx,+pae');
    expect(defaultCpuModel({ accel: 'emulated', arch: 'x86_64' })).toBe('qemu64');
  });

  it('checks kernel arguments: printable ASCII, at most 2048', () => {
    expect(kernelArgsError('--console=/dev/com1')).toBeUndefined();
    expect(kernelArgsError('a\tb')).toMatch(/printable ASCII/);
    expect(kernelArgsError('café')).toMatch(/printable ASCII/);
    expect(kernelArgsError('x'.repeat(2049))).toMatch(/2048/);
    expect(kernelArgsError('x'.repeat(2048))).toBeUndefined();
  });
});
