import { MAP_KEYS } from './drafts';
import type { ConfigValue } from './types';

const BARE = /^[A-Za-z0-9_-]+$/;
const NUMBER = /^-?\d+$/;

/** A key segment, quoted when TOML needs it. */
const seg = (s: string) => (BARE.test(s) ? s : JSON.stringify(s));

/** One value in TOML: numbers and booleans bare, text and list entries quoted. */
function literal(v: ConfigValue): string {
  if (Array.isArray(v)) return `[${v.map((e) => JSON.stringify(e)).join(', ')}]`;
  const s = v as string;
  return NUMBER.test(s) || s === 'true' || s === 'false' ? s : JSON.stringify(s);
}

/**
 * The saved values written back as TOML, for reading: tables in key order. Comments and the
 * file's own layout are not known here.
 */
export function toToml(saved: Readonly<Record<string, ConfigValue>>): string {
  const tables = new Map<string, string[]>();
  for (const key of Object.keys(saved).sort()) {
    if ((MAP_KEYS as readonly string[]).includes(key)) continue;
    const value = saved[key];
    if (value === undefined) continue;
    const parts = key.split('.');
    // Map entries (hardware.ports.<name>, images.<image>.build_args.<ARG>) keep their last segment as the key.
    const table = parts.slice(0, -1).map(seg).join('.');
    const lines = tables.get(table) ?? [];
    lines.push(`${seg(parts.at(-1) ?? '')} = ${literal(value)}`);
    tables.set(table, lines);
  }
  const out: string[] = [];
  for (const [table, lines] of tables) out.push(`[${table}]`, ...lines, '');
  return out.join('\n').trimEnd() + '\n';
}
