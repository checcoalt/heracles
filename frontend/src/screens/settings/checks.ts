import { settingOf } from './groups';
import type { ConfigValue } from './types';
import { checkMapEntry, checkOverride, checkSetting } from './validate';

/** What is wrong with a drafted key's value, reading other keys through valueOf; undefined when fine. */
export function checkKey(key: string, valueOf: (key: string) => ConfigValue | undefined): string | undefined {
  const value = valueOf(key);
  if (value === undefined) return undefined;
  const def = settingOf(key);
  if (def) return checkSetting(def, value);
  if (key.startsWith('deployment.build_args.')) return checkOverride(String(value));
  if (key === 'hardware.ports' || key === 'hardware.devices')
    return checkMap(value as readonly string[], key.endsWith('devices'));
  return undefined;
}

/** The first problem of a hardware map's entries: a malformed one, or a name used twice. */
export function checkMap(entries: readonly string[], device: boolean): string | undefined {
  const names = new Set<string>();
  for (const e of entries) {
    const problem = checkMapEntry(e, device);
    if (problem) return `${e || 'An empty entry'}: ${problem}`;
    const name = e.slice(0, e.indexOf('=')).trim();
    if (names.has(name)) return `${name} is listed twice.`;
    names.add(name);
  }
  return undefined;
}

/** The per-entry errors of a hardware map, for its list editor. */
export function mapEntryErrors(entries: readonly string[], device: boolean): (string | undefined)[] {
  const seen = new Set<string>();
  return entries.map((e) => {
    const problem = checkMapEntry(e, device);
    if (problem) return problem;
    const name = e.slice(0, e.indexOf('=')).trim();
    if (seen.has(name)) return `${name} is listed twice.`;
    seen.add(name);
    return undefined;
  });
}
