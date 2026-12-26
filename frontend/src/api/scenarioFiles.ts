import { Code, ConnectError, type Client } from '@connectrpc/connect';
import type { ScenarioFile } from '../screens/scenarioEditor/files/types';
import { managementClient } from './client';
import { collect, startDownload } from './download';
import { ApiError, call, toApiError } from './errors';
import type { ListScenarioFilesResponse, ManagementService } from './generated/heracles/v1/management_pb';
import type { SourceRevisions } from './sourceRevisions';

/** The files under a scenario's src/files, with the revision the listing belongs to. */
export interface FileListing {
  files: ScenarioFile[];
  /** Every folder, empty ones included: the tree places the rest by the files' paths. */
  folders: string[];
  /** The largest file a write takes, and the editor opens. */
  maxFileBytes: number;
  revision: string;
}

/** A text file's content and the revision it was read at. */
export interface FileText {
  content: string;
  revision: string;
}

/** The calls of the Files panel on one scenario; every write takes the revision its view read. */
export interface ScenarioFilesApi {
  list: () => Promise<FileListing>;
  read: (path: string) => Promise<FileText>;
  /** Writes a file whole, text or bytes, over one of the same path. */
  save: (path: string, content: string | Blob, read: string) => Promise<string>;
  remove: (path: string, read: string) => Promise<string>;
  makeFolder: (path: string, read: string) => Promise<string>;
  /** Moves a file or folder; the nodes that name it follow, on the backend. */
  rename: (from: string, to: string, read: string) => Promise<string>;
  /** The bytes of a file, for the page itself: a picture to show, what Undo puts back. */
  download: (path: string) => Promise<Blob>;
  /** Starts the browser's download of a file. */
  startDownload: (path: string) => void;
}

/** A write refused because the sources changed since the revision it carried (ABORTED). */
export class StaleRevisionError extends ApiError {
  constructor(message: string) {
    super(message, 'conflict');
    this.name = 'StaleRevisionError';
  }
}

/** A text file the editor opens; anything else downloads. A name with no extension counts as text. */
const TEXT_NAME =
  /(^|\/)[^./]+$|\.(py|st|il|txt|md|json|ya?ml|toml|ini|cfg|conf|sh|sql|csv|xml|c|h|cpp|hpp|js|ts|lua|rules|env|service|html|css|log)$/i;

/** A picture the canvas's Image tool can place. */
const IMAGE_NAME = /\.(png|jpe?g|gif|svg|webp)$/i;

/** Whether the editor opens the file as text. The listing does not say, so the name decides. */
export function isTextPath(path: string): boolean {
  return TEXT_NAME.test(path);
}

/** Whether the file is a picture. */
export function isImagePath(path: string): boolean {
  return IMAGE_NAME.test(path);
}

/** The listing as the panel reads it: files with their size and kind, and the folders. */
export function listingFromWire(r: ListScenarioFilesResponse): FileListing {
  return {
    files: r.entries
      .filter((e) => !e.isDir)
      .map((e) => ({
        path: e.path,
        size: Number(e.sizeBytes),
        ...(!isTextPath(e.path) && { binary: true }),
      })),
    folders: r.entries.filter((e) => e.isDir).map((e) => e.path),
    maxFileBytes: Number(r.maxFileBytes),
    revision: r.revision,
  };
}

/** The error of a failed write: a stale revision apart, as the panel acts on it differently. */
export function writeError(e: unknown): ApiError {
  if (e instanceof ConnectError && e.code === Code.Aborted)
    return new StaleRevisionError(e.rawMessage || 'The scenario changed since it was read.');
  return toApiError(e);
}

/** The client the file calls use; tests pass a stand-in. */
export type FileClient = Pick<
  Client<typeof ManagementService>,
  | 'listScenarioFiles'
  | 'getScenarioFile'
  | 'putScenarioFile'
  | 'deleteScenarioFile'
  | 'makeScenarioDirectory'
  | 'renameScenarioFile'
  | 'downloadScenarioFile'
>;

/**
 * The file calls of scenario `scenarioId`. Writes go through `revisions`, shared with the scenario's other
 * views, so a write by the canvas does not make the panel's next one a conflict, and back.
 */
export function scenarioFilesApi(
  scenarioId: string,
  revisions: SourceRevisions,
  management: FileClient = managementClient,
): ScenarioFilesApi {
  /** Runs a write at the newest revision of `read`, as an ApiError when it fails. */
  const write = async (read: string, run: (expected: string) => Promise<{ revision: string }>) => {
    try {
      return await revisions.write(read, async (expectedRevision) => (await run(expectedRevision)).revision);
    } catch (e) {
      throw writeError(e);
    }
  };
  return {
    list: () => call(async () => listingFromWire(await management.listScenarioFiles({ scenarioId }))),
    read: (path) =>
      call(async () => {
        const { content, revision } = await management.getScenarioFile({ scenarioId, path });
        return { content, revision };
      }),
    save: async (path, content, read) => {
      const bytes = new Uint8Array(await new Blob([content]).arrayBuffer());
      return write(read, (expectedRevision) =>
        management.putScenarioFile({ scenarioId, path, content: bytes, expectedRevision }),
      );
    },
    remove: (path, read) =>
      write(read, (expectedRevision) =>
        management.deleteScenarioFile({ scenarioId, path, expectedRevision }),
      ),
    makeFolder: (path, read) =>
      write(read, (expectedRevision) =>
        management.makeScenarioDirectory({ scenarioId, path, expectedRevision }),
      ),
    rename: (from, to, read) =>
      write(read, async (expectedRevision) => {
        await management.renameScenarioFile({ scenarioId, oldPath: from, newPath: to, expectedRevision });
        // Not recorded as this tab's: the nodes may have changed, which the canvas takes from the
        // scenario's watch, or from the conflict of its next save, as any other client's change.
        return { revision: expectedRevision };
      }),
    download: (path) => call(() => collect(management.downloadScenarioFile({ scenarioId, path }))),
    startDownload: (path) => {
      startDownload(['scenarios', scenarioId, 'file'], { path });
    },
  };
}
