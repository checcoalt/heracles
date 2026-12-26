import { describe, expect, it } from 'vitest';
import { MAX_LINE, logLines } from './logLines';

/** The lines of a log that arrives in `chunks`. */
async function linesOf(chunks: readonly Uint8Array[]): Promise<string[]> {
  const stream = (async function* () {
    for (const chunk of chunks) {
      await Promise.resolve();
      yield { chunk };
    }
  })();
  const lines: string[] = [];
  for await (const line of logLines(stream)) lines.push(line);
  return lines;
}

const bytes = (text: string) => new TextEncoder().encode(text);

describe('logLines', () => {
  it('joins lines and characters cut between two chunks, and gives an open last line', async () => {
    const all = bytes('one\n\ncitt\u00e0 \u{1f600}\nlast');
    expect(await linesOf([...all].map((b) => Uint8Array.of(b)))).toEqual([
      'one',
      '',
      'citt\u00e0 \u{1f600}',
      'last',
    ]);
    expect(await linesOf([all])).toEqual(['one', '', 'citt\u00e0 \u{1f600}', 'last']);
  });

  it('replaces what is not UTF-8 and gives nothing for an empty log', async () => {
    expect(await linesOf([Uint8Array.of(0x61, 0xe0, 0x0a, 0x62, 0x0a)])).toEqual(['a\ufffd', 'b']);
    expect(await linesOf([])).toEqual([]);
  });

  it('drops the one carriage return a serial console ends its lines with', async () => {
    const slices = ['boot\r', '\n50%\r60%\r\n', 'two\r\r\nlogin:\r'].map(bytes);
    expect(await linesOf(slices)).toEqual(['boot', '50%\r60%', 'two\r', 'login:']);
  });

  it('gives a line without an end in pieces, as it comes, losing nothing', async () => {
    const line = '\u{1f600}'.repeat(MAX_LINE);
    const lines = await linesOf([bytes(`x${line}`), bytes('\nnext\n')]);
    expect(lines.length).toBeGreaterThan(2);
    expect(Math.max(...lines.map((l) => l.length))).toBeLessThanOrEqual(MAX_LINE);
    expect(lines.slice(0, -1).join('')).toBe(`x${line}`);
    expect(lines.at(-1)).toBe('next');
    // A piece never ends inside a character.
    expect(lines.slice(1).every((l) => !/^[\udc00-\udfff]/.test(l))).toBe(true);
  });
});
