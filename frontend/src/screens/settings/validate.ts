import type { ConfigValue, SettingDef } from './types';

const DURATION = /^(\d+(\.\d+)?(ns|us|ms|s|m|h))+$/;
const WHOLE = /^\d+$/;

/** A duration TOML accepts and the backend reads as positive: 500ms, 5s, 1h30m. */
export function checkDuration(v: string): string | undefined {
  if (!DURATION.test(v.trim())) return 'Enter a duration such as 500ms, 5s or 2m.';
  if (!/[1-9]/.test(v)) return 'Enter a duration above zero.';
  return undefined;
}

/** What is wrong with a setting's value, or undefined. */
export function checkSetting(def: SettingDef, value: ConfigValue | undefined): string | undefined {
  if (value === undefined) return undefined;
  if (typeof value !== 'string')
    return value.some((e) => e.trim() === '') ? 'Fill in or remove the empty entries.' : undefined;
  const v = value.trim();
  switch (def.kind) {
    case 'duration':
      return checkDuration(v);
    case 'number':
    case 'bytes':
      return WHOLE.test(v) ? undefined : 'Enter a whole number.';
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
