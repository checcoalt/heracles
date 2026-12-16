import { describe, expect, it } from 'vitest';
import { consoleLine, goQuote, quoteIfNeeded, recordParts } from './logRecord';

describe('goQuote', () => {
  it('escapes as strconv.Quote does', () => {
    expect(goQuote('plain')).toBe('"plain"');
    expect(goQuote('say "hi"')).toBe('"say \\"hi\\""');
    expect(goQuote('a\\b')).toBe('"a\\\\b"');
    expect(goQuote('l1\nl2\tx\r')).toBe('"l1\\nl2\\tx\\r"');
    expect(goQuote('\x07\b\f\v')).toBe('"\\a\\b\\f\\v"');
  });

  it('writes terminal escapes and other control characters as hex, never raw', () => {
    expect(goQuote('\x1b[31mred\x1b[0m')).toBe('"\\x1b[31mred\\x1b[0m"');
    expect(goQuote('\x00\x7f')).toBe('"\\x00\\x7f"');
    expect(goQuote('\u009b2J')).toBe('"\\u009b2J"');
    expect(goQuote('‮')).toBe('"\\u202e"');
    expect(goQuote('\u{e0001}')).toBe('"\\U000e0001"');
  });

  it('keeps printable non-ASCII text and replaces a lone surrogate', () => {
    expect(goQuote('café')).toBe('"café"');
    expect(goQuote('x\ud800')).toBe('"x\\ufffd"');
  });
});

describe('quoteIfNeeded', () => {
  it('leaves a plain word bare', () => {
    expect(quoteIfNeeded('plc-1')).toBe('plc-1');
    expect(quoteIfNeeded('/var/lib:ro')).toBe('/var/lib:ro');
    expect(quoteIfNeeded('')).toBe('');
  });

  it('quotes a space, a quote, an equals sign or a control character', () => {
    expect(quoteIfNeeded('image built')).toBe('"image built"');
    expect(quoteIfNeeded('a"b')).toBe('"a\\"b"');
    expect(quoteIfNeeded('k=v')).toBe('"k=v"');
    expect(quoteIfNeeded('x\x1b]0;title\x07')).toBe('"x\\x1b]0;title\\a"');
  });
});

describe('recordParts and consoleLine', () => {
  const line = {
    time: '14:02:30.112',
    level: 'warn' as const,
    component: 'deployment',
    message: 'slow start',
    attrs: { node: 'r3', waited: '4 s', evil: '\x1b[2J' },
  };

  it('writes the record as the backend console does', () => {
    expect(consoleLine(line)).toBe(
      '14:02:30.112 WARN  [deployment] "slow start" node=r3 waited="4 s" evil="\\x1b[2J"',
    );
  });

  it('pads every level to five columns', () => {
    for (const level of ['trace', 'debug', 'info', 'warn', 'error'] as const)
      expect(recordParts({ ...line, level }).level).toHaveLength(5);
  });

  it('omits an empty component and quotes an odd one and an odd key', () => {
    expect(consoleLine({ time: 't', level: 'info', message: 'm' })).toBe('t INFO  m');
    expect(recordParts({ ...line, component: 'a b' }).component).toBe('["a b"]');
    expect(recordParts({ ...line, attrs: { 'bad key': 'v' } }).attrs).toEqual([' "bad key"=v']);
  });
});
