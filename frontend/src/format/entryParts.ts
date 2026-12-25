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

/**
 * "files/a:/etc/a:copy" gives source scenario, path files/a, target /etc/a and access copy; an
 * absolute path is the host's, and the default access, read-only, is empty.
 */
export function splitBind(entry: string): EntryTableRow {
  const [path = '', target = '', ...rest] = entry.split(':');
  const access = rest.join(':');
  return {
    source: path.startsWith('/') ? 'host' : 'scenario',
    path,
    target,
    access: access === 'ro' ? '' : access,
  };
}

/** The entry of a file or folder row: "path:target[:access]", a host path always absolute. */
export function joinBind(row: EntryTableRow): string {
  const typed = row.path ?? '';
  const path = row.source === 'host' && typed !== '' && !typed.startsWith('/') ? `/${typed}` : typed;
  const target = row.target ?? '';
  const access = row.access ?? '';
  if (path === '' && target === '' && access === '') return '';
  return `${path}:${target}${access ? `:${access}` : ''}`;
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

/**
 * The column an entry's message belongs to, so the table shows it on that cell: the one the
 * message is about, otherwise the first that is typed.
 */
export function errorColumn(list: 'env' | 'binds' | 'ports', message: string): string {
  if (list === 'ports') return message.includes('tcp or udp') ? 'protocol' : 'host';
  if (list === 'binds') return message.includes('in the container') ? 'target' : 'path';
  return 'name';
}
