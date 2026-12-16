import { describe, expect, it } from 'vitest';
import { convertCommand } from './convert';

describe('convertCommand', () => {
  it('converts to a qcow2 of the same base name', () => {
    expect(convertCommand('opnsense.vmdk', 'vmdk')).toBe(
      'qemu-img convert -p -f vmdk -O qcow2 opnsense.vmdk opnsense.qcow2',
    );
  });

  it('flattens a qcow2 into a copy, never over itself', () => {
    expect(convertCommand('kali.qcow2', 'qcow2')).toBe(
      'qemu-img convert -p -f qcow2 -O qcow2 kali.qcow2 kali-flat.qcow2',
    );
  });

  it('decompresses archives and quotes names a shell would split', () => {
    expect(convertCommand('chr.img.xz', 'xz')).toBe('unxz --keep chr.img.xz');
    expect(convertCommand("it's my disk.vdi", 'vdi')).toBe(
      `qemu-img convert -p -f vdi -O qcow2 'it'\\''s my disk.vdi' 'it'\\''s my disk.qcow2'`,
    );
  });
});
