import { Code, ConnectError, type Client } from '@connectrpc/connect';
import type { BufferState, ScenarioFile } from '../screens/scenarioEditor/files/types';
import { controlClient, managementClient } from './client';
import { collect } from './download';
import { ApiError, call, toApiError } from './errors';
import type { ControlService } from './generated/heracles/v1/control_pb';
import { EditingBufferState } from './generated/heracles/v1/editing_pb';
import type { ListScenarioFilesResponse, ManagementService } from './generated/heracles/v1/management_pb';
import type { SourceRevisions } from './sourceRevisions';

/** The files under a scenario's src/files, with the revision the listing belongs to. */
export interface FileListing {
  files: ScenarioFile[];
  /** Every folder, empty ones included: the tree places the rest by the files' paths. */
  folders: string[];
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
  /** The largest file a write takes, from the backend's configuration; undefined if unknown. */
  limit: () => Promise<number | undefined>;
  read: (path: string) => Promise<FileText>;
  save: (path: string, content: string, read: string) => Promise<string>;
  upload: (path: string, content: Blob, read: string) => Promise<string>;
  remove: (path: string, read: string) => Promise<string>;
  makeFolder: (path: string, read: string) => Promise<string>;
  rename: (from: string, to: string, read: string) => Promise<string>;
  download: (path: string) => Promise<Blob>;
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

/**
 * GetScenarioFile and PutScenarioFile take a path relative to src/, under src/files; the other
 * file calls take it relative to src/files.
 */
export function srcPath(path: string): string {
  return `files/${path}`;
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
    revision: r.revision,
  };
}

const BUFFER_STATE: Record<BufferState, EditingBufferState> = {
  dirty: EditingBufferState.DIRTY,
  saving: EditingBufferState.SAVING,
  error: EditingBufferState.ERROR,
};

/** The file editors' unsaved work as an editing session reports it, by the path a person reads. */
export function buffersToWire(
  buffers: Readonly<Record<string, BufferState>>,
): { path: string; state: EditingBufferState }[] {
  return Object.entries(buffers).map(([path, state]) => ({
    path: `src/files/${path}`,
    state: BUFFER_STATE[state],
  }));
}

/** The error of a failed write: a stale revision apart, as the panel acts on it differently. */
export function writeError(e: unknown): ApiError {
  if (e instanceof ConnectError && e.code === Code.Aborted)
    return new StaleRevisionError(e.rawMessage || 'The scenario changed since it was read.');
  return toApiError(e);
}

/** The clients the file calls use; tests pass stand-ins. */
export interface FileClients {
  management: Pick<
    Client<typeof ManagementService>,
    | 'listScenarioFiles'
    | 'getScenarioFile'
    | 'putScenarioFile'
    | 'uploadScenarioFile'
    | 'deleteScenarioFile'
    | 'makeScenarioDirectory'
    | 'renameScenarioFile'
    | 'downloadScenarioFile'
  >;
  control: Pick<Client<typeof ControlService>, 'getConfig'>;
}

/**
 * The file calls of scenario `scenarioId`. Writes go through `revisions`, shared with the scenario's other
 * views, so a write by the canvas does not make the panel's next one a conflict, and back.
 */
export function scenarioFilesApi(
  scenarioId: string,
  revisions: SourceRevisions,
  clients: FileClients = { management: managementClient, control: controlClient },
): ScenarioFilesApi {
  const { management, control } = clients;
  /** Runs a write at the newest revision of `read`, as an ApiError when it fails. */
  const write = async (read: string, run: (expected: string) => Promise<{ revision: string }>) => {
    try {
      return await revisions.write(read, async (expectedRevision) => (await run(expectedRevision)).revision);
    } catch (e) {
      throw writeError(e);
    }
  };
  // The limit is fixed at the backend's boot: read it once.
  let limit: Promise<number | undefined> | undefined;
  return {
    list: () => call(async () => listingFromWire(await management.listScenarioFiles({ scenarioId }))),
    limit: () =>
      (limit ??= control
        .getConfig({})
        .then((r) => Number(r.running?.values['management.max_file_bytes']) || undefined)
        .catch(() => undefined)),
    read: (path) =>
      call(async () => {
        const { content, revision } = await management.getScenarioFile({ scenarioId, path: srcPath(path) });
        return { content, revision };
      }),
    save: (path, content, read) =>
      write(read, (expectedRevision) =>
        management.putScenarioFile({ scenarioId, path: srcPath(path), content, expectedRevision }),
      ),
    upload: async (path, content, read) => {
      const bytes = new Uint8Array(await content.arrayBuffer());
      return write(read, (expectedRevision) =>
        management.uploadScenarioFile({ scenarioId, path, content: bytes, expectedRevision }),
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
      write(read, (expectedRevision) =>
        management.renameScenarioFile({ scenarioId, oldPath: from, newPath: to, expectedRevision }),
      ),
    download: (path) => call(() => collect(management.downloadScenarioFile({ scenarioId, path }))),
  };
}
