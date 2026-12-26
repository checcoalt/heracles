/** The chunks of a server stream as one Blob, for content the page itself reads. */
export async function collect(chunks: AsyncIterable<{ chunk: Uint8Array }>): Promise<Blob> {
  const parts: BlobPart[] = [];
  // A copy: the transport may reuse the buffer it hands over.
  for await (const { chunk } of chunks) parts.push(chunk.slice());
  return new Blob(parts);
}

/**
 * Starts the browser's own download of a file the backend serves, and names: the page holds none of
 * it, and may be left. `address` is the path of the file under /download/, segment by segment. The
 * browser, not the page, tells how it goes.
 */
export function startDownload(
  address: readonly string[],
  query: Readonly<Record<string, string>> = {},
): void {
  const link = document.createElement('a');
  link.href = `/download/${address.map(encodeURIComponent).join('/')}`;
  link.search = new URLSearchParams(query).toString();
  // Without it, a refusal would open in place of the page.
  link.download = '';
  link.click();
}

/** Saves a Blob made in the page as a file of the browser's downloads, under `name`. */
export function saveBlob(blob: Blob, name: string): void {
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = name;
  link.click();
  // The click has started the download; the URL can go at the next turn.
  window.setTimeout(() => {
    URL.revokeObjectURL(url);
  }, 0);
}

/** Reads a server stream to its end; the stream's own error rejects. */
export async function drain(stream: AsyncIterable<unknown>): Promise<void> {
  const events = stream[Symbol.asyncIterator]();
  let step = await events.next();
  while (!step.done) step = await events.next();
}
