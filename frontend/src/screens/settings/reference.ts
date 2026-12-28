import type { ConfigValue } from './types';

/** One key of config.toml as docs/config-reference.md describes it. */
export interface ReferenceRow {
  key: string;
  /** The shipped value as the page keeps values; undefined when the reference gives it in words. */
  default: ConfigValue | undefined;
  description: string;
}

/** The cells of a table row. */
const cellsOf = (row: string) =>
  row
    .split(/(?<!\\)\|/)
    .slice(1, -1)
    .map((c) => c.trim());

/** The names a cell gives as code. */
const names = (cell: string) => [...cell.matchAll(/`([^`]+)`/g)].map((m) => m[1] ?? '');

/** Markdown read as plain text: no "(see ...)" of another section, links by their words, code without its marks. */
const plain = (cell: string) =>
  cell
    .replace(/ \(see \[[^\]]*\]\([^)]*\)\)/g, '')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/`|\\(?=\|)/g, '');

/** A default written in TOML as code: a list, or a scalar's text. */
function valueOf(cell: string): ConfigValue | undefined {
  const toml = /^`(.*)`$/.exec(cell)?.[1];
  if (toml === undefined) return undefined;
  return /^["[]/.test(toml) ? (JSON.parse(toml) as ConfigValue) : toml;
}

/**
 * The keys the configuration reference documents, in its order. Each section `[table]` holds a table
 * of its keys; the section of a table with many names, `[deployment.images.<image>]`, describes the
 * keys once and then lists each name with its defaults.
 */
export function readReference(markdown: string): ReferenceRow[] {
  const rows: ReferenceRow[] = [];
  let section: string | undefined;
  let head: string[] = [];
  let shared = new Map<string, string>();
  for (const line of markdown.split('\n')) {
    if (line.startsWith('#')) {
      section = /^#+ `\[(.+)\]`$/.exec(line)?.[1];
      shared = new Map();
      continue;
    }
    if (section === undefined || !line.startsWith('|') || line.startsWith('| :')) continue;
    const cells = cellsOf(line);
    const [first = '', second = ''] = cells;
    if (first === 'Key' || first === 'Table') {
      head = cells;
    } else if (head[0] === 'Table') {
      head.forEach((column, i) => {
        const [key] = names(column);
        const description = shared.get(key ?? '');
        if (key === undefined || description === undefined || i === 0) return;
        const table = section?.replace(/<\w+>/, names(first)[0] ?? '') ?? '';
        rows.push({ key: `${table}.${key}`, default: valueOf(cells[i] ?? ''), description });
      });
    } else {
      const description = plain(cells.at(-1) ?? '');
      for (const name of names(first)) {
        if (head.includes('Default'))
          rows.push({ key: `${section}.${name}`, default: valueOf(second), description });
        else shared.set(name, description);
      }
    }
  }
  return rows;
}
