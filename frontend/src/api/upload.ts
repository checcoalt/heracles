import { managementClient, uploadClient } from './client';
import { call, toApiError } from './errors';
import type { MessageInitShape } from '@bufbuild/protobuf';
import type { BeginUploadRequestSchema, BeginUploadResponse } from './generated/heracles/v1/management_pb';

/** Where an upload goes: a scenario archive to import, or a disk image of the VM library. */
export type UploadTarget = NonNullable<MessageInitShape<typeof BeginUploadRequestSchema>['target']>;

/**
 * Sends the bytes of an upload the backend has accepted, reporting the share sent; resolves to the
 * names of the files an import left out of the scenario. The signal cancels it, with an AbortError.
 */
export type Send = (progress: (share: number) => void, signal?: AbortSignal) => Promise<readonly string[]>;

/** Asks the backend to take a file for its target; rejects with why it does not, before any byte is sent. */
export async function beginUpload(target: UploadTarget, file: File): Promise<Send> {
  const session = await call(() => managementClient.beginUpload({ target, sizeBytes: BigInt(file.size) }));
  return (progress, signal) => send(session, file, progress, signal);
}

/**
 * Sends a file in the slices the backend accepts and hands it to its target. A cancel or any other
 * failure ends the session and drops what it staged: an upload starts again from the first byte.
 */
async function send(
  { uploadId: id, chunkBytes }: BeginUploadResponse,
  file: File,
  progress: (share: number) => void,
  signal?: AbortSignal,
): Promise<readonly string[]> {
  const cancelled = () => new DOMException('Cancelled', 'AbortError');
  // Read through a function: the signal changes between two awaits, which narrowing cannot see.
  const stopped = () => signal?.aborted === true;
  const slice = Math.max(1, Number(chunkBytes));
  try {
    for (let offset = 0; offset < file.size; offset += slice) {
      if (stopped()) throw cancelled();
      const chunk = new Uint8Array(await file.slice(offset, offset + slice).arrayBuffer());
      await uploadClient.appendUpload({ uploadId: id, offset: BigInt(offset), chunk });
      progress(Math.min(1, (offset + chunk.byteLength) / file.size));
    }
    if (stopped()) throw cancelled();
  } catch (e) {
    await managementClient.abortUpload({ uploadId: id }).catch(() => undefined);
    throw e instanceof DOMException ? e : toApiError(e);
  }
  // Whether it succeeds or not, the commit ends the session.
  return call(async () => (await managementClient.commitUpload({ uploadId: id })).ignoredFiles);
}
