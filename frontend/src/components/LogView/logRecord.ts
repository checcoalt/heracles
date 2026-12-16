export type LogLevel = 'trace' | 'debug' | 'info' | 'warn' | 'error';

/** One record, as the backend logs it: level, component, message and key=value attributes. */
export interface LogLine {
  /** "14:02:31.204". */
  time: string;
  level: LogLevel;
  component?: string;
  message: string;
  attrs?: Readonly<Record<string, string>>;
}

// Spelled out on five columns, as the backend console writes them (docs/cli-output.md).
const TAG: Record<LogLevel, string> = {
  trace: 'TRACE',
  debug: 'DEBUG',
  info: 'INFO ',
  warn: 'WARN ',
  error: 'ERROR',
};

/** The level as the console writes it, padded to five columns. */
export function levelTag(level: LogLevel): string {
  return TAG[level];
}

// strconv.IsPrint: letters, marks, numbers, punctuation, symbols and the ASCII space.
const PRINTABLE = /^[\p{L}\p{M}\p{N}\p{P}\p{S} ]$/u;

const ESCAPES: Readonly<Record<string, string>> = {
  '\x07': '\\a',
  '\b': '\\b',
  '\f': '\\f',
  '\n': '\\n',
  '\r': '\\r',
  '\t': '\\t',
  '\v': '\\v',
  '"': '\\"',
  '\\': '\\\\',
};

/** A code point in hex on `width` digits, lowercase as Go writes it. */
const hex = (c: number, width: number) => c.toString(16).padStart(width, '0');

/**
 * `s` as Go's strconv.Quote writes it: in double quotes, with quotes, backslashes and every
 * character that is not printable escaped, so no text can carry a terminal escape.
 */
export function goQuote(s: string): string {
  let out = '"';
  for (const ch of s) {
    const c = ch.codePointAt(0) ?? 0;
    const named = ESCAPES[ch];
    if (named) out += named;
    else if (c >= 0xd800 && c <= 0xdfff) out += '\\ufffd';
    else if (PRINTABLE.test(ch)) out += ch;
    else if (c < 0x80) out += `\\x${hex(c, 2)}`;
    else if (c < 0x10000) out += `\\u${hex(c, 4)}`;
    else out += `\\U${hex(c, 8)}`;
  }
  return `${out}"`;
}

/** Whether a character forces its text to be quoted: a space, a quote, "=" or anything unprintable. */
function forcesQuote(ch: string): boolean {
  return ch === ' ' || ch === '"' || ch === '=' || !PRINTABLE.test(ch);
}

/** `s` bare when it is plain, Go-quoted when it holds a space, a quote, "=" or a control character. */
export function quoteIfNeeded(s: string): string {
  for (const ch of s) if (forcesQuote(ch)) return goQuote(s);
  return s;
}

/** A record's parts as the console writes them, each already quoted where needed. */
export interface RecordParts {
  time: string;
  level: string;
  /** "[orchestration]"; absent when the record has no component. */
  component?: string;
  message: string;
  /** " key=value", one per attribute, with the leading space. */
  attrs: string[];
}

/** The parts of a record in the backend console's form (backend/logging, colorHandler). */
export function recordParts(line: LogLine): RecordParts {
  return {
    time: line.time,
    level: levelTag(line.level),
    ...(line.component && { component: `[${quoteIfNeeded(line.component)}]` }),
    message: quoteIfNeeded(line.message),
    attrs: Object.entries(line.attrs ?? {}).map(([k, v]) => ` ${quoteIfNeeded(k)}=${quoteIfNeeded(v)}`),
  };
}

/**
 * A record as one console line: time, the level on five columns, the component in brackets, the
 * message and the key=value attributes.
 */
export function consoleLine(line: LogLine): string {
  const p = recordParts(line);
  const head = [p.time, p.level, ...(p.component ? [p.component] : []), p.message].join(' ');
  return head + p.attrs.join('');
}

/** A whole log as a text file, one console line per record. */
export function logText(lines: readonly LogLine[]): string {
  return lines.map(consoleLine).join('\n') + (lines.length > 0 ? '\n' : '');
}
