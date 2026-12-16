import { describe, expect, it } from 'vitest';
import { canConvert, nameProblem, shows, usersText } from './library';
import { SAMPLE_IMAGES } from './sampleImages';
import type { VMImage } from './types';

const image = (name: string): VMImage => {
  const i = SAMPLE_IMAGES.find((x) => x.name === name);
  if (!i) throw new Error(name);
  return i;
};

describe('shows', () => {
  it('searches the name and the format', () => {
    expect(shows(image('vyos-1.4.qcow2'), 'VYOS', '', '')).toBe(true);
    expect(shows(image('opnsense-24.7.vmdk'), 'vmware', '', '')).toBe(true);
    expect(shows(image('vyos-1.4.qcow2'), 'kali', '', '')).toBe(false);
  });

  it('filters by role, by needing work and by use', () => {
    const names = (u: Parameters<typeof shows>[2], use: Parameters<typeof shows>[3] = '') =>
      SAMPLE_IMAGES.filter((i) => shows(i, '', u, use)).map((i) => i.name);
    expect(names('kernel')).toEqual(['zephyr-plc.elf', 'rtems-rtu.exe']);
    expect(names('none')).toHaveLength(3);
    expect(names('', 'unused')).not.toContain('windows10-hmi.qcow2');
    expect(names('disk', 'used')).toEqual(['windows10-hmi.qcow2', 'vyos-1.4.qcow2']);
  });
});

describe('nameProblem', () => {
  it('accepts a plain file name', () => {
    expect(nameProblem('disk.qcow2', [])).toBeUndefined();
  });

  it.each([
    ['', /Enter/],
    [' disk.qcow2', /spaces/],
    ['vm/disk.qcow2', /folders/],
    ['.hidden', /dot/],
    ['vyos-1.4.qcow2', /already/],
  ])('refuses %j', (name, why) => {
    expect(nameProblem(name, ['vyos-1.4.qcow2'])).toMatch(why);
  });
});

describe('usersText', () => {
  it('counts node types and scenarios apart', () => {
    expect(usersText(image('windows10-hmi.qcow2'))).toBe('2 node types and 3 scenarios');
    expect(usersText(image('zephyr-plc.elf'))).toBe('1 node type');
  });
});

describe('canConvert', () => {
  it('converts or flattens disks, but leaves archives to the user', () => {
    expect(canConvert(image('opnsense-24.7.vmdk'))).toBe(true);
    expect(canConvert(image('kali-overlay.qcow2'))).toBe(true);
    expect(canConvert(image('mikrotik-chr-7.15.img.xz'))).toBe(false);
    expect(canConvert(image('vyos-1.4.qcow2'))).toBe(false);
  });
});
