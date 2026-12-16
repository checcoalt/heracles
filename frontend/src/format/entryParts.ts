import type { EntryTableRow } from '../components';

/**
 * The parts of the list entries the editor shows as table columns. Each entry is still stored as
 * one string, checked by the same validators: split on read, joined on write. An empty row joins
 * to an empty string, so it is reported as an empty entry.
 */

/** "TZ=UTC" gives name TZ and value UTC; the value keeps any later "=". */
export function splitEnv(entry: string): EntryTableRow {
  const at = entry.indexOf('=');
  return at < 0 ? { name: entry, value: '' } : { name: entry.slice(0, at), value: entry.slice(at + 1) };
}

/** The entry of an env row: "NAME=value". */
export function joinEnv(row: EntryTableRow): string {
  const name = row.name ?? '';
  const value = row.value ?? '';
  return name === '' && value === '' ? '' : `${name}=${value}`;
}

/** "data:/srv:ro" gives host data, container /srv and mode ro. */
export function splitMount(entry: string): EntryTableRow {
  const parts = entry.split(':');
  const last = parts.at(-1) ?? '';
  const hasMode = parts.length >= 3 && (last === 'ro' || last === 'rw');
  const body = hasMode ? parts.slice(0, -1) : parts;
  return { host: body[0] ?? '', container: body.slice(1).join(':'), mode: hasMode ? last : '' };
}

/** The entry of a mount row: "host:container[:mode]". */
export function joinMount(row: EntryTableRow): string {
  const host = row.host ?? '';
  const container = row.container ?? '';
  const mode = row.mode ?? '';
  if (host === '' && container === '' && mode === '') return '';
  return `${host}:${container}${mode ? `:${mode}` : ''}`;
}

/** "8080:80/tcp" gives host 8080, container 80 and protocol tcp. */
export function splitPort(entry: string): EntryTableRow {
  const slash = entry.indexOf('/');
  const ports = slash < 0 ? entry : entry.slice(0, slash);
  const protocol = slash < 0 ? '' : entry.slice(slash + 1);
  const colon = ports.indexOf(':');
  return colon < 0
    ? { host: ports, container: '', protocol }
    : { host: ports.slice(0, colon), container: ports.slice(colon + 1), protocol };
}

/** The entry of a port row: "host:container[/protocol]". */
export function joinPort(row: EntryTableRow): string {
  const host = row.host ?? '';
  const container = row.container ?? '';
  const protocol = row.protocol ?? '';
  if (host === '' && container === '' && protocol === '') return '';
  return `${host}:${container}${protocol ? `/${protocol}` : ''}`;
}

/** "historian/config.yaml /etc/historian.yaml" gives file and path, split at the first space. */
export function splitSeed(entry: string): EntryTableRow {
  const m = /^(\S*)\s+([\s\S]*)$/.exec(entry);
  return m ? { file: m[1] ?? '', path: m[2] ?? '' } : { file: entry, path: '' };
}

/** The entry of a seed file row: "file path", joined with one space. */
export function joinSeed(row: EntryTableRow): string {
  const file = row.file ?? '';
  const path = row.path ?? '';
  return file === '' && path === '' ? '' : `${file} ${path}`;
}

/**
 * The column an entry's message belongs to, so the table shows it on that cell: the protocol or
 * mode when the message is about it, otherwise the first column.
 */
export function errorColumn(list: 'env' | 'mounts' | 'ports', message: string): string {
  if (list === 'ports') return message.includes('tcp or udp') ? 'protocol' : 'host';
  if (list === 'mounts') {
    if (message.includes('read-only')) return 'mode';
    return message.includes('absolute container path') ? 'container' : 'host';
  }
  return 'name';
}
