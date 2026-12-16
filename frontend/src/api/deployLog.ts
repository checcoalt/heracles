import type { LogLevel, LogLine } from '../components';
import { controlClient } from './client';
import { collect } from './download';
import { ApiError, call } from './errors';
import { logTime } from './run';

/** slog's level names; one with an offset ("DEBUG-2", "INFO+1") is read by its name. */
const LEVELS: Readonly<Record<string, LogLevel>> = {
  TRACE: 'trace',
  DEBUG: 'debug',
  INFO: 'info',
  WARN: 'warn',
  ERROR: 'error',
};

/** The keys every record has, which the line shows in its own columns rather than as attributes. */
const OWN_KEYS = new Set(['time', 'level', 'msg', 'component', 'source']);

/** A level name as the log view reads it; an unknown one reads as info. */
function levelOf(name: string): LogLevel {
  return LEVELS[/^[A-Z]+/.exec(name)?.[0] ?? ''] ?? 'info';
}

/** "14:02:30.112" from an RFC 3339 time; the text itself when it is not one. */
function timeOf(text: string): string {
  const d = new Date(text);
  return Number.isNaN(d.getTime()) ? text : logTime(d);
}

/** Appends the UTF-8 bytes of `ch` to `out`. */
function utf8(out: number[], ch: string): void {
  out.push(...new TextEncoder().encode(ch));
}

const SIMPLE: Readonly<Record<string, number>> = {
  a: 7,
  b: 8,
  f: 12,
  n: 10,
  r: 13,
  t: 9,
  v: 11,
  '\\': 92,
  '"': 34,
  "'": 39,
};

/**
 * Reads a Go-quoted string that starts at `from` (on its opening quote): its text, and the index
 * after its closing quote. A string cut short ends at the end of the line.
 */
function unquote(s: string, from: number): { text: string; next: number } {
  const bytes: number[] = [];
  let i = from + 1;
  while (i < s.length && s[i] !== '"') {
    const ch = s[i] ?? '';
    if (ch !== '\\') {
      const cp = s.codePointAt(i) ?? 0;
      const one = String.fromCodePoint(cp);
      utf8(bytes, one);
      i += one.length;
      continue;
    }
    const e = s[i + 1] ?? '';
    const simple = SIMPLE[e];
    if (simple !== undefined) {
      bytes.push(simple);
      i += 2;
    } else if (e === 'x') {
      bytes.push(parseInt(s.slice(i + 2, i + 4), 16) || 0);
      i += 4;
    } else if (e === 'u' || e === 'U') {
      const n = e === 'u' ? 4 : 8;
      utf8(
        bytes,
        String.fromCodePoint(Math.min(parseInt(s.slice(i + 2, i + 2 + n), 16) || 0xfffd, 0x10ffff)),
      );
      i += 2 + n;
    } else if (/[0-7]/.test(e)) {
      bytes.push(parseInt(s.slice(i + 1, i + 4), 8) & 0xff);
      i += 4;
    } else {
      utf8(bytes, e);
      i += 2;
    }
  }
  return { text: new TextDecoder().decode(new Uint8Array(bytes)), next: i + 1 };
}

/** The key=value pairs of one slog text line, in order; values unquoted. */
export function parseLogfmt(line: string): [string, string][] {
  const pairs: [string, string][] = [];
  let i = 0;
  while (i < line.length) {
    while (line[i] === ' ') i++;
    if (i >= line.length) break;
    const eq = line.indexOf('=', i);
    const space = line.indexOf(' ', i);
    // A word without "=" is not a pair: the line is not slog's.
    if (eq === -1 || (space !== -1 && space < eq)) return [];
    const key = line.slice(i, eq);
    i = eq + 1;
    if (line[i] === '"') {
      const { text, next } = unquote(line, i);
      pairs.push([key, text]);
      i = next;
    } else {
      const end = line.indexOf(' ', i);
      pairs.push([key, line.slice(i, end === -1 ? undefined : end)]);
      i = end === -1 ? line.length : end;
    }
  }
  return pairs;
}

/** A JSON attribute value as text: strings as they are, anything else as JSON. */
function textOf(v: unknown): string {
  return typeof v === 'string' ? v : JSON.stringify(v);
}

/** A record from its fields, whichever encoding they came from. */
function record(fields: readonly (readonly [string, string])[]): LogLine | undefined {
  const get = (k: string) => fields.find(([key]) => key === k)?.[1];
  const msg = get('msg');
  const level = get('level');
  if (msg === undefined || level === undefined) return undefined;
  const component = get('component');
  return {
    time: timeOf(get('time') ?? ''),
    level: levelOf(level),
    ...(component && { component }),
    message: msg,
    attrs: Object.fromEntries(fields.filter(([k]) => !OWN_KEYS.has(k))),
  };
}

/** The fields of one JSON line, in order; none when it is not a JSON object. */
function jsonFields(line: string): [string, string][] {
  try {
    const json: unknown = JSON.parse(line);
    if (json === null || typeof json !== 'object') return [];
    return Object.entries(json).map(([k, v]) => [k, textOf(v)]);
  } catch {
    return [];
  }
}

/** One line of the log as a record; a line that is not slog's shows whole as an info message. */
function parseLine(line: string): LogLine {
  const fields = line.startsWith('{') ? jsonFields(line) : parseLogfmt(line);
  return record(fields) ?? { time: '', level: 'info', message: line };
}

/**
 * A scenario's var/deploy.log as records. The backend writes it with slog, as text (key=value,
 * Go-quoted) or as JSON lines, after the [logging] format; both are read.
 */
export function parseDeployLog(text: string): LogLine[] {
  return text
    .split('\n')
    .map((l) => l.replace(/\r$/, ''))
    .filter((l) => l !== '')
    .map(parseLine);
}

/** The deploy log of a scenario: its text, or undefined before its first build or deploy. */
export function readDeployLog(id: string): Promise<string | undefined> {
  return call(async () => {
    const blob = await collect(controlClient.downloadDeployLog({ scenarioId: id }));
    return new TextDecoder().decode(await blob.arrayBuffer());
  }).catch((e: unknown) => {
    if (e instanceof ApiError && e.failure === 'not-found') return undefined;
    throw e;
  });
}
