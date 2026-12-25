import { managementClient, uploadClient } from './client';
import { call, toApiError } from './errors';
import type { MessageInitShape } from '@bufbuild/protobuf';
import type { BeginUploadRequestSchema } from './generated/heracles/v1/management_pb';

/** Where an upload goes: a scenario archive to import, or a disk image of the VM library. */
export type UploadTarget = NonNullable<MessageInitShape<typeof BeginUploadRequestSchema>['target']>;

/**
 * Uploads a file in the slices the backend accepts, reporting the share sent, and hands it to its
 * target; resolves to the names of the files an import left out of the scenario. The signal cancels
 * it: the session and what it staged are dropped, and the call rejects with an AbortError. Any other
 * failure ends the session too: an upload starts again from the first byte.
 */
export async function uploadFile(
  target: UploadTarget,
  file: File,
  progress: (share: number) => void,
  signal?: AbortSignal,
): Promise<readonly string[]> {
  const cancelled = () => new DOMException('Cancelled', 'AbortError');
  // Read through a function: the signal changes between two awaits, which narrowing cannot see.
  const stopped = () => signal?.aborted === true;
  if (stopped()) throw cancelled();
  const session = await call(() => managementClient.beginUpload({ target, sizeBytes: BigInt(file.size) }));
  const id = session.uploadId;
  const slice = Math.max(1, Number(session.chunkBytes));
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
