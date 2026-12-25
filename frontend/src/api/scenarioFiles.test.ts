import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from './errors';
import { ListScenarioFilesResponseSchema } from './generated/heracles/v1/management_pb';
import {
  StaleRevisionError,
  isImagePath,
  isTextPath,
  listingFromWire,
  scenarioFilesApi,
  writeError,
  type FileClient,
} from './scenarioFiles';
import { SourceRevisions } from './sourceRevisions';

describe('listingFromWire', () => {
  it('splits files from folders, with sizes, and marks what the editor cannot open', () => {
    const listing = listingFromWire(
      create(ListScenarioFilesResponseSchema, {
        entries: [
          { path: 'files/plc', isDir: true },
          { path: 'files/plc/plant.py', sizeBytes: 2150n },
          { path: 'files/captures/baseline.pcap', sizeBytes: 2_516_582n },
          { path: 'files/firmware', isDir: true },
        ],
        revision: 'r7',
        maxFileBytes: 1024n,
      }),
    );
    expect(listing).toEqual({
      files: [
        { path: 'files/plc/plant.py', size: 2150 },
        { path: 'files/captures/baseline.pcap', size: 2_516_582, binary: true },
      ],
      folders: ['files/plc', 'files/firmware'],
      maxFileBytes: 1024,
      revision: 'r7',
    });
  });

  it('lists nothing for a scenario with no files yet', () => {
    expect(listingFromWire(create(ListScenarioFilesResponseSchema, { revision: 'r1' }))).toEqual({
      files: [],
      folders: [],
      maxFileBytes: 0,
      revision: 'r1',
    });
  });
});

describe('file kinds', () => {
  it('opens scripts, programs, configurations and names with no extension as text', () => {
    for (const p of ['plc/plant.py', 'a.ST', 'cfg/app.yaml', 'notes/README', 'x/Dockerfile', 'h.sql'])
      expect(isTextPath(p), p).toBe(true);
    for (const p of ['logo.png', 'model.fmu', 'cap.pcap', 'prog.zip', '.hidden.bin'])
      expect(isTextPath(p), p).toBe(false);
  });

  it('knows the pictures the Image tool places', () => {
    expect(isImagePath('hmi/logo.PNG')).toBe(true);
    expect(isImagePath('a.svg')).toBe(true);
    expect(isImagePath('plant.py')).toBe(false);
  });
});

describe('writeError', () => {
  it('tells a stale revision apart from a taken name and any other failure', () => {
    const stale = writeError(new ConnectError('scenario changed', Code.Aborted));
    expect(stale).toBeInstanceOf(StaleRevisionError);
    expect(stale.message).toBe('scenario changed');
    const taken = writeError(new ConnectError('path exists', Code.AlreadyExists));
    expect(taken).not.toBeInstanceOf(StaleRevisionError);
    expect(taken.failure).toBe('conflict');
    expect(writeError(new ConnectError('bad path', Code.InvalidArgument)).failure).toBe('invalid');
  });
});

/** A stand-in client that records each request and answers with the next revision. */
function client(overrides: Partial<FileClient> = {}) {
  const calls: { method: string; req: unknown }[] = [];
  let rev = 1;
  const write = (method: string) => (req: unknown) => {
    calls.push({ method, req });
    rev += 1;
    return Promise.resolve({ revision: `r${String(rev)}` });
  };
  const management = {
    listScenarioFiles: vi.fn(() =>
      Promise.resolve(create(ListScenarioFilesResponseSchema, { entries: [], revision: 'r1' })),
    ),
    getScenarioFile: vi.fn((req: unknown) => {
      calls.push({ method: 'get', req });
      return Promise.resolve({ content: 'x = 1\n', revision: 'r1' });
    }),
    putScenarioFile: vi.fn(write('put')),
    deleteScenarioFile: vi.fn(write('delete')),
    makeScenarioDirectory: vi.fn(write('mkdir')),
    renameScenarioFile: vi.fn(write('rename')),
    downloadScenarioFile: vi.fn(() =>
      (async function* chunks() {
        await Promise.resolve();
        yield { chunk: new Uint8Array([1, 2]) };
        yield { chunk: new Uint8Array([3]) };
      })(),
    ),
    ...overrides,
  };
  return { calls, management: management as unknown as FileClient };
}

describe('scenarioFilesApi', () => {
  it('sends every path as it is, and text and bytes through one write', async () => {
    const { calls, management } = client();
    const api = scenarioFilesApi('lab', new SourceRevisions(), management);
    await expect(api.read('files/plc/plant.py')).resolves.toEqual({ content: 'x = 1\n', revision: 'r1' });
    await expect(api.save('files/plc/plant.py', 'y', 'r1')).resolves.toBe('r2');
    await api.remove('files/plc/plant.py', 'r1');
    await api.makeFolder('files/empty', 'r1');
    await api.save('files/hmi/logo.png', new Blob([new Uint8Array([9])]), 'r1');
    const at = (path: string, expectedRevision: string) => ({ scenarioId: 'lab', path, expectedRevision });
    expect(calls).toEqual([
      { method: 'get', req: { scenarioId: 'lab', path: 'files/plc/plant.py' } },
      { method: 'put', req: { ...at('files/plc/plant.py', 'r1'), content: new Uint8Array([121]) } },
      // Each later write carries the revision the one before produced, though its view read r1.
      { method: 'delete', req: at('files/plc/plant.py', 'r2') },
      { method: 'mkdir', req: at('files/empty', 'r3') },
      { method: 'put', req: { ...at('files/hmi/logo.png', 'r4'), content: new Uint8Array([9]) } },
    ]);
  });

  it('leaves a rename for the canvas to meet as a change made elsewhere', async () => {
    const { calls, management } = client();
    const revisions = new SourceRevisions();
    await scenarioFilesApi('lab', revisions, management).rename('files/plc', 'files/control', 'r1');
    expect(calls).toEqual([
      {
        method: 'rename',
        req: { scenarioId: 'lab', oldPath: 'files/plc', newPath: 'files/control', expectedRevision: 'r1' },
      },
    ]);
    expect(revisions.latest('r1')).toBe('r1');
  });

  it('downloads a file as one Blob of its chunks', async () => {
    const { management } = client();
    const blob = await scenarioFilesApi('lab', new SourceRevisions(), management).download('files/cap.pcap');
    expect([...new Uint8Array(await blob.arrayBuffer())]).toEqual([1, 2, 3]);
  });

  it('rejects a stale write as StaleRevisionError and a failed read as an ApiError', async () => {
    const { management } = client({
      putScenarioFile: vi.fn(() => Promise.reject(new ConnectError('changed', Code.Aborted))),
      getScenarioFile: vi.fn(() => Promise.reject(new ConnectError('no such file', Code.NotFound))),
    });
    const api = scenarioFilesApi('lab', new SourceRevisions(), management);
    await expect(api.save('files/a.py', '', 'r1')).rejects.toBeInstanceOf(StaleRevisionError);
    const read = api.read('files/a.py');
    await expect(read).rejects.toBeInstanceOf(ApiError);
    await expect(read).rejects.toMatchObject({ failure: 'not-found', message: 'no such file' });
  });
});
