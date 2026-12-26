import { describe, expect, it } from 'vitest';
import { canConvert, shows, usageOf, usersText } from './library';
import { SAMPLE_IMAGES, SAMPLE_USERS } from './sampleImages';
import type { ImageUser, VMImage } from './types';

const image = (name: string): VMImage => {
  const i = SAMPLE_IMAGES.find((x) => x.name === name);
  if (!i) throw new Error(name);
  return i;
};
const BROKEN: ImageUser = {
  kind: 'scenario',
  id: 'old',
  name: 'old',
  images: [],
  loadError: 'does not parse',
};

describe('usageOf', () => {
  it('finds who names the image, and knows that nobody does only when everybody was read', () => {
    const use = usageOf('vyos-1.4.qcow2', SAMPLE_USERS);
    expect(use.users.map((u) => u.id)).toEqual(['vyos-router', 'dam']);
    expect(use.known).toBe(true);
    expect(usageOf('pfsense-2.7.qcow2', SAMPLE_USERS)).toEqual({ users: [], known: true });
    expect(usageOf('pfsense-2.7.qcow2', [...SAMPLE_USERS, BROKEN])).toEqual({ users: [], known: false });
    expect(usageOf('pfsense-2.7.qcow2', undefined)).toEqual({ users: [], known: false });
  });
});

describe('shows', () => {
  const free = { users: [], known: true };

  it('searches the name and the format', () => {
    expect(shows(image('vyos-1.4.qcow2'), free, 'VYOS', '', '')).toBe(true);
    expect(shows(image('opnsense-24.7.vmdk'), free, 'vmware', '', '')).toBe(true);
    expect(shows(image('vyos-1.4.qcow2'), free, 'kali', '', '')).toBe(false);
  });

  it('filters by role, by needing work and by use', () => {
    const names = (
      u: Parameters<typeof shows>[3],
      use: Parameters<typeof shows>[4] = '',
      all: readonly ImageUser[] = SAMPLE_USERS,
    ) => SAMPLE_IMAGES.filter((i) => shows(i, usageOf(i.name, all), '', u, use)).map((i) => i.name);
    expect(names('kernel')).toEqual(['zephyr-plc.elf', 'rtems-rtu.exe']);
    expect(names('none')).toHaveLength(3);
    expect(names('', 'unused')).toContain('pfsense-2.7.qcow2');
    expect(names('', 'unused')).not.toContain('windows10-hmi.qcow2');
    expect(names('disk', 'used')).toEqual(['windows10-hmi.qcow2', 'vyos-1.4.qcow2']);
    // A user that could not be read may name any image: none is unused for sure.
    expect(names('', 'unused', [...SAMPLE_USERS, BROKEN])).toEqual([]);
  });
});

describe('usersText', () => {
  it('counts node types and scenarios apart', () => {
    expect(usersText(usageOf('windows10-hmi.qcow2', SAMPLE_USERS).users)).toBe(
      '2 node types and 3 scenarios',
    );
    expect(usersText(usageOf('zephyr-plc.elf', SAMPLE_USERS).users)).toBe('1 node type');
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
