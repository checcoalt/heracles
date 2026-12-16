import { describe, expect, it } from 'vitest';
import { formatBytes } from './bytes';

const KIB = 1024;
const MIB = KIB * 1024;
const GIB = MIB * 1024;

describe('formatBytes', () => {
  it('prints bytes below one KiB as whole bytes', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(512)).toBe('512 B');
    expect(formatBytes(1023)).toBe('1023 B');
  });

  it('labels each power of 1024 with its binary unit', () => {
    expect(formatBytes(KIB)).toBe('1.0 KiB');
    expect(formatBytes(3 * MIB)).toBe('3.0 MiB');
    expect(formatBytes(18.6 * GIB)).toBe('18.6 GiB');
    expect(formatBytes(2 * GIB * 1024)).toBe('2.0 TiB');
  });

  it('keeps one decimal below 100 and none above', () => {
    expect(formatBytes(64 * MIB)).toBe('64.0 MiB');
    expect(formatBytes(438 * MIB)).toBe('438 MiB');
  });

  it('moves to the next unit when rounding reaches 1024', () => {
    expect(formatBytes(1023.9 * MIB)).toBe('1.0 GiB');
  });

  it('never prints a negative size', () => {
    expect(formatBytes(-1)).toBe('0 B');
  });
});
