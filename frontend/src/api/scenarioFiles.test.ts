import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from './errors';
import { EditingBufferState } from './generated/heracles/v1/editing_pb';
import { ListScenarioFilesResponseSchema } from './generated/heracles/v1/management_pb';
import {
  StaleRevisionError,
  buffersToWire,
  isImagePath,
  isTextPath,
  listingFromWire,
  scenarioFilesApi,
  writeError,
  type FileClients,
} from './scenarioFiles';
import { SourceRevisions } from './sourceRevisions';

describe('listingFromWire', () => {
  it('splits files from folders, with sizes, and marks what the editor cannot open', () => {
    const listing = listingFromWire(
      create(ListScenarioFilesResponseSchema, {
        entries: [
          { path: 'plc', isDir: true },
          { path: 'plc/plant.py', sizeBytes: 2150n },
          { path: 'captures/baseline.pcap', sizeBytes: 2_516_582n },
          { path: 'firmware', isDir: true },
        ],
        revision: 'r7',
      }),
    );
    expect(listing).toEqual({
      files: [
        { path: 'plc/plant.py', size: 2150 },
        { path: 'captures/baseline.pcap', size: 2_516_582, binary: true },
      ],
      folders: ['plc', 'firmware'],
      revision: 'r7',
    });
  });

  it('lists nothing for a scenario with no files yet', () => {
    expect(listingFromWire(create(ListScenarioFilesResponseSchema, { revision: 'r1' }))).toEqual({
      files: [],
      folders: [],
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

describe('buffersToWire', () => {
  it('reports each unsaved buffer by the path a person reads, with its state', () => {
    expect(buffersToWire({ 'plc/plant.py': 'dirty', 'a.st': 'saving', 'b.st': 'error' })).toEqual([
      { path: 'src/files/plc/plant.py', state: EditingBufferState.DIRTY },
      { path: 'src/files/a.st', state: EditingBufferState.SAVING },
      { path: 'src/files/b.st', state: EditingBufferState.ERROR },
    ]);
    expect(buffersToWire({})).toEqual([]);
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

/** Stand-in clients that record each request and answer with the next revision. */
function clients(overrides: Partial<FileClients['management']> = {}) {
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
    uploadScenarioFile: vi.fn(write('upload')),
    deleteScenarioFile: vi.fn(write('delete')),
    makeScenarioDirectory: vi.fn(write('mkdir')),
    renameScenarioFile: vi.fn(write('rename')),
    downloadScenarioFile: vi.fn((req: unknown) => {
      calls.push({ method: 'download', req });
      return (async function* chunks() {
        await Promise.resolve();
        yield { chunk: new Uint8Array([1, 2]) };
        yield { chunk: new Uint8Array([3]) };
      })();
    }),
    ...overrides,
  };
  const control = {
    getConfig: vi.fn(() => Promise.resolve({ running: { values: { 'management.max_file_bytes': '1024' } } })),
  };
  return { calls, set: { management, control } as unknown as FileClients, control };
}

describe('scenarioFilesApi', () => {
  it('reads and writes text under src/files, and other calls relative to it', async () => {
    const { calls, set } = clients();
    const api = scenarioFilesApi('lab', new SourceRevisions(), set);
    await expect(api.read('plc/plant.py')).resolves.toEqual({ content: 'x = 1\n', revision: 'r1' });
    await expect(api.save('plc/plant.py', 'y', 'r1')).resolves.toBe('r2');
    await api.rename('plc', 'control', 'r1');
    await api.remove('control/plant.py', 'r1');
    await api.makeFolder('empty', 'r1');
    await api.upload('hmi/logo.png', new Blob([new Uint8Array([9])]), 'r1');
    expect(calls).toEqual([
      { method: 'get', req: { scenarioId: 'lab', path: 'files/plc/plant.py' } },
      {
        method: 'put',
        req: { scenarioId: 'lab', path: 'files/plc/plant.py', content: 'y', expectedRevision: 'r1' },
      },
      // Each later write carries the revision the one before produced, though its view read r1.
      {
        method: 'rename',
        req: { scenarioId: 'lab', oldPath: 'plc', newPath: 'control', expectedRevision: 'r2' },
      },
      { method: 'delete', req: { scenarioId: 'lab', path: 'control/plant.py', expectedRevision: 'r3' } },
      { method: 'mkdir', req: { scenarioId: 'lab', path: 'empty', expectedRevision: 'r4' } },
      {
        method: 'upload',
        req: {
          scenarioId: 'lab',
          path: 'hmi/logo.png',
          content: new Uint8Array([9]),
          expectedRevision: 'r5',
        },
      },
    ]);
  });

  it('downloads a file as one Blob of its chunks', async () => {
    const { set } = clients();
    const blob = await scenarioFilesApi('lab', new SourceRevisions(), set).download('cap.pcap');
    expect([...new Uint8Array(await blob.arrayBuffer())]).toEqual([1, 2, 3]);
  });

  it('rejects a stale write as StaleRevisionError and a failed read as an ApiError', async () => {
    const { set } = clients({
      putScenarioFile: vi.fn(() => Promise.reject(new ConnectError('changed', Code.Aborted))),
      getScenarioFile: vi.fn(() => Promise.reject(new ConnectError('no such file', Code.NotFound))),
    });
    const api = scenarioFilesApi('lab', new SourceRevisions(), set);
    await expect(api.save('a.py', '', 'r1')).rejects.toBeInstanceOf(StaleRevisionError);
    const read = api.read('a.py');
    await expect(read).rejects.toBeInstanceOf(ApiError);
    await expect(read).rejects.toMatchObject({ failure: 'not-found', message: 'no such file' });
  });

  it('reads the upload limit once, and none when the configuration does not answer', async () => {
    const { set, control } = clients();
    const api = scenarioFilesApi('lab', new SourceRevisions(), set);
    await expect(api.limit()).resolves.toBe(1024);
    await expect(api.limit()).resolves.toBe(1024);
    expect(control.getConfig).toHaveBeenCalledOnce();
    control.getConfig.mockImplementation(() => Promise.reject(new Error('down')));
    await expect(scenarioFilesApi('lab', new SourceRevisions(), set).limit()).resolves.toBeUndefined();
  });

  it('lists the files with the revision', async () => {
    const { set } = clients();
    await expect(scenarioFilesApi('lab', new SourceRevisions(), set).list()).resolves.toEqual({
      files: [],
      folders: [],
      revision: 'r1',
    });
  });
});
