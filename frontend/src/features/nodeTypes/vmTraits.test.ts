import { describe, expect, it } from 'vitest';
import { SAMPLE_NODE_TYPES } from './sampleNodeTypes';
import { DEFAULT_TRAITS, defaultCpuModel, kernelArgsError, storedTraits, traitsFromKind } from './vmTraits';
import { toYaml } from './yaml';

describe('VM launch traits', () => {
  it('maps the legacy kinds as the backend does on read', () => {
    expect(traitsFromKind('windows')).toEqual({ ...DEFAULT_TRAITS, diskBus: 'sata', display: 'graphical' });
    expect(traitsFromKind('pfsense')).toEqual({ ...DEFAULT_TRAITS, diskBus: 'sata' });
    for (const k of ['linux', 'vyos', 'opnsense', 'mikrotik'] as const)
      expect(traitsFromKind(k)).toEqual(DEFAULT_TRAITS);
    expect(traitsFromKind('zephyr')).toEqual({
      ...DEFAULT_TRAITS,
      boot: 'kernel',
      arch: 'i386',
      accel: 'emulated',
    });
    expect(traitsFromKind('rtems')).toMatchObject({ boot: 'kernel', kernelArgs: '--console=/dev/com1' });
  });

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

  it('stores only the traits that differ from the defaults', () => {
    expect(storedTraits(DEFAULT_TRAITS)).toEqual([]);
    expect(storedTraits(traitsFromKind('windows'))).toEqual([
      ['disk_bus', 'sata'],
      ['display', 'graphical'],
    ]);
    // A kernel boot never stores a disk bus; kernel arguments go only with it.
    expect(storedTraits({ ...DEFAULT_TRAITS, boot: 'kernel', diskBus: 'sata', kernelArgs: ' x ' })).toEqual([
      ['boot', 'kernel'],
      ['kernel_args', 'x'],
    ]);
    expect(storedTraits({ ...DEFAULT_TRAITS, kernelArgs: 'x', cpuModel: 'Skylake' })).toEqual([
      ['cpu_model', 'Skylake'],
    ]);
  });

  it('writes the traits in the vm block of the file, and no kind', () => {
    const zephyr = SAMPLE_NODE_TYPES.find((t) => t.id === 'zephyr');
    if (!zephyr) throw new Error('sample missing');
    const y = toYaml(zephyr);
    expect(y).toContain('  boot: kernel\n');
    expect(y).toContain('  accel: emulated\n');
    expect(y).toContain('  arch: i386\n');
    expect(y).not.toContain('kind');
    expect(y).not.toContain('disk_bus');
  });
});
