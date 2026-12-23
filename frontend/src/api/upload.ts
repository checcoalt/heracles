import { managementClient, uploadClient } from './client';
import { call, toApiError } from './errors';
import type { MessageInitShape } from '@bufbuild/protobuf';
import type { BeginUploadRequestSchema } from './generated/heracles/v1/management_pb';

/** Where an upload goes: a scenario archive to import, or a disk image of the VM library. */
export type UploadTarget = NonNullable<MessageInitShape<typeof BeginUploadRequestSchema>['target']>;

/**
 * Uploads a file in the slices the backend accepts, reporting the share sent, and hands it to its
 * target. The signal cancels it: the session and what it staged are dropped, and the call rejects
 * with an AbortError. Any other failure drops the session too.
 */
export async function uploadFile(
  target: UploadTarget,
  file: File,
  progress: (share: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  const cancelled = () => new DOMException('Cancelled', 'AbortError');
  // Read through a function: the signal changes between two awaits, which narrowing cannot see.
  const stopped = () => signal?.aborted === true;
  if (stopped()) throw cancelled();
  const session = await call(() => managementClient.beginUpload({ target }));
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
    await managementClient.commitUpload({ uploadId: id });
  } catch (e) {
    // The commit drops the session itself; anything before it leaves staged bytes behind.
    await managementClient.abortUpload({ uploadId: id }).catch(() => undefined);
    throw e instanceof DOMException ? e : toApiError(e);
  }
}
