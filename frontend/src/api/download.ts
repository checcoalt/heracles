/** The chunks of a server stream as one Blob, reporting the bytes received as they arrive. */
export async function collect(
  chunks: AsyncIterable<{ chunk: Uint8Array }>,
  onProgress?: (received: number) => void,
): Promise<Blob> {
  // Blobs, not arrays: the browser can move them out of the page's memory, and a run takes gigabytes.
  const parts: Blob[] = [];
  let received = 0;
  for await (const { chunk } of chunks) {
    // The copy is for the types: a Blob takes no view of a buffer that may be shared.
    parts.push(new Blob([chunk.slice()]));
    received += chunk.byteLength;
    onProgress?.(received);
  }
  return new Blob(parts);
}

/** Saves a Blob as a file of the browser's downloads, under `name`. */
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
