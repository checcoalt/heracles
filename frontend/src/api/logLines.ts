/** The most characters of a line shown as one: a longer line, or one without an end, comes in pieces. */
export const MAX_LINE = 64 * 1024;

/**
 * The lines of a log that arrives in slices of bytes, cut anywhere: a line or a character split
 * between two slices comes whole, bytes that are not UTF-8 are replaced, and what follows the last
 * line end comes when the log ends. The carriage return before a line end, as a vm's serial console
 * writes it, is dropped.
 */
export async function* logLines(slices: AsyncIterable<{ chunk: Uint8Array }>): AsyncGenerator<string> {
  const decoder = new TextDecoder();
  let rest = '';
  for await (const { chunk } of slices) {
    const lines = (rest + decoder.decode(chunk, { stream: true })).split('\n');
    rest = lines.pop() ?? '';
    for (const line of lines) yield* pieces(line.replace(/\r$/, ''));
    if (rest.length > MAX_LINE) {
      const cut = [...pieces(rest)];
      rest = cut.pop() ?? '';
      yield* cut;
    }
  }
  rest += decoder.decode();
  if (rest) yield* pieces(rest.replace(/\r$/, ''));
}

/** `line` in pieces of at most MAX_LINE, none ending inside a character. */
function* pieces(line: string): Generator<string> {
  let at = 0;
  while (line.length - at > MAX_LINE) {
    const inside = /[\ud800-\udbff]/.test(line.charAt(at + MAX_LINE - 1));
    const end = at + MAX_LINE - (inside ? 1 : 0);
    yield line.slice(at, end);
    at = end;
  }
  yield line.slice(at);
}
