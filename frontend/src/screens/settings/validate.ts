import type { ConfigValue, SettingDef } from './types';

const DURATION = /^(\d+(\.\d+)?(ns|us|ms|s|m|h))+$/;
const WHOLE = /^\d+$/;
const LOOPBACK = new Set(['localhost', '127.0.0.1', '[::1]']);

/** A duration TOML accepts and the backend reads as positive: 500ms, 5s, 1h30m. */
export function checkDuration(v: string): string | undefined {
  if (!DURATION.test(v.trim())) return 'Enter a duration such as 500ms, 5s or 2m.';
  if (!/[1-9]/.test(v)) return 'Enter a duration above zero.';
  return undefined;
}

/** An https URL, or http to this machine. */
export function checkUrl(v: string): string | undefined {
  let url: URL;
  try {
    url = new URL(v.trim());
  } catch {
    return 'Enter a full URL, such as https://api.example.com/v1.';
  }
  if (url.protocol === 'https:') return undefined;
  if (url.protocol === 'http:' && LOOPBACK.has(url.hostname)) return undefined;
  return 'Use https, or http only to localhost, 127.0.0.1 or [::1].';
}

/** What is wrong with a setting's value, or undefined. */
export function checkSetting(def: SettingDef, value: ConfigValue | undefined): string | undefined {
  if (value === undefined) return undefined;
  if (typeof value !== 'string') {
    if (value.some((e) => e.trim() === '')) return 'Fill in or remove the empty entries.';
    if (def.entries === 'duration') {
      // The first entry that is not a duration, named by its position in the list.
      for (const [i, entry] of value.entries()) {
        const problem = checkDuration(entry);
        if (problem) return `Entry ${String(i + 1)}: ${problem}`;
      }
    }
    return undefined;
  }
  const v = value.trim();
  switch (def.kind) {
    case 'duration':
      return checkDuration(v);
    case 'number':
    case 'bytes':
      return WHOLE.test(v) ? undefined : 'Enter a whole number.';
    case 'url':
      return checkUrl(v);
    case 'select':
      return def.options?.includes(v) ? undefined : `Choose one of ${def.options?.join(', ') ?? ''}.`;
    default:
      return undefined;
  }
}

/** One framework image ARG override: a non-empty value on one line. */
export function checkOverride(v: string): string | undefined {
  if (v.trim() === '') return 'Enter a value, or reset to the Dockerfile default.';
  if (/[\r\n]/.test(v)) return 'Keep the value on one line.';
  return undefined;
}

/** A hardware map entry written as name=value; devices take an absolute path. */
export function checkMapEntry(entry: string, device: boolean): string | undefined {
  const at = entry.indexOf('=');
  const name = at < 0 ? '' : entry.slice(0, at).trim();
  const value = at < 0 ? '' : entry.slice(at + 1).trim();
  if (!name || !value)
    return device
      ? 'Write it as name=/dev/path, such as mcu-a=/dev/ttyACM0.'
      : 'Write it as name=interface, such as uplink-a=enp3s0.';
  if (device && !value.startsWith('/')) return 'The device must be an absolute path, such as /dev/ttyACM0.';
  return undefined;
}
