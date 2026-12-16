import { describe, expect, it } from 'vitest';
import { checkKey, checkMap, mapEntryErrors } from './checks';
import { GROUPS, groupOfKey } from './groups';
import { SETTINGS } from './settingsSchema';
import { toToml } from './toml';
import type { ConfigValue } from './types';
import { checkDuration, checkUrl } from './validate';

/** A valueOf over a plain record. */
const from = (r: Record<string, ConfigValue>) => (k: string) => r[k];

describe('checks', () => {
  it('reads durations, URLs and whole numbers', () => {
    expect(checkDuration('1h30m')).toBeUndefined();
    expect(checkDuration('0s')).toBe('Enter a duration above zero.');
    expect(checkDuration('5 seconds')).toMatch(/duration such as/);
    expect(checkUrl('https://api.example.com/v1')).toBeUndefined();
    expect(checkUrl('http://127.0.0.1:11434/v1')).toBeUndefined();
    expect(checkUrl('http://api.example.com')).toMatch(/Use https/);
    expect(checkKey('deployment.default_pids_limit', from({ 'deployment.default_pids_limit': '5.5' }))).toBe(
      'Enter a whole number.',
    );
    expect(checkKey('logging.level', from({ 'logging.level': 'loud' }))).toMatch(/Choose one of/);
  });

  it('checks hardware entries and pin overrides', () => {
    expect(checkMap(['a=eth0', 'a=eth1'], false)).toBe('a is listed twice.');
    expect(checkMap(['mcu=ttyACM0'], true)).toMatch(/absolute path/);
    expect(mapEntryErrors(['a=eth0', 'oops', 'a=eth1'], false)).toEqual([
      undefined,
      expect.stringMatching(/name=interface/),
      'a is listed twice.',
    ]);
    expect(
      checkKey(
        'deployment.build_args.frr.FRR_VERSION',
        from({ 'deployment.build_args.frr.FRR_VERSION': ' ' }),
      ),
    ).toMatch(/Enter a value/);
  });
});

describe('groups', () => {
  it('places every setting in exactly one group', () => {
    for (const s of SETTINGS) {
      const holders = GROUPS.filter((g) => g.sections.some((sec) => sec.settings.includes(s)));
      expect(
        holders.map((g) => g.id),
        s.key,
      ).toHaveLength(1);
    }
    expect(groupOfKey('deployment.build_args.frr.FRR_VERSION')?.id).toBe('deployment');
    expect(groupOfKey('hardware.ports')?.id).toBe('hardware');
  });

  it('keeps everyday settings in every group that has a table', () => {
    for (const g of GROUPS.filter((x) => x.sections.length > 0)) {
      expect(g.sections.flatMap((s) => s.settings).length, g.id).toBeGreaterThan(0);
    }
  });
});

describe('toToml', () => {
  it('writes tables, quoted text and lists', () => {
    const t = toToml({
      'logging.level': 'info',
      'logging.color': 'true',
      'deployment.default_pids_limit': '512',
      'hardware.ports.uplink-a': 'enp3s0',
      'deployment.bind_mount_allowlist': ['/srv/a', '/srv/b'],
      'hardware.ports': ['uplink-a=enp3s0'],
    });
    expect(t).toContain('[logging]\ncolor = true\nlevel = "info"');
    expect(t).toContain(
      '[deployment]\nbind_mount_allowlist = ["/srv/a", "/srv/b"]\ndefault_pids_limit = 512',
    );
    expect(t).toContain('[hardware.ports]\nuplink-a = "enp3s0"');
  });
});
