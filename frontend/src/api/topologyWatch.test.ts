import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { REOPEN_MS } from './follow';
import { Phase } from './generated/heracles/v1/control_pb';
import { GetScenarioResponseSchema } from './generated/heracles/v1/management_pb';
import { TopologySchema } from './generated/heracles/v1/topology_pb';

// The backend client, driven by each test: the order of a save's answer and its watch event.
const backend = vi.hoisted(() => ({
  putTopology: vi.fn(),
  getScenario: vi.fn(),
  watchScenario: vi.fn(),
  listNodeTypes: vi.fn(() => Promise.resolve({ types: [] })),
  listProtocolTypes: vi.fn(() => Promise.resolve({ types: [] })),
}));
vi.mock('./client', async (real) => ({
  ...(await real<typeof import('./client')>()),
  managementClient: backend,
  controlClient: {
    status: () => Promise.resolve({ phase: Phase.STOPPED, failure: '', nodes: [], links: [] }),
  },
}));

const { openScenario } = await import('./topology');

/** A promise and the function that resolves it. */
function deferred<T>() {
  let resolve: (v: T) => void = () => undefined;
  const promise = new Promise<T>((r) => (resolve = r));
  return { promise, resolve };
}

/** Opens lab, read at r1, and watches it over streams that each send their revisions and end. */
async function watching(...streams: (readonly string[] | Error)[]) {
  backend.getScenario.mockResolvedValue(create(GetScenarioResponseSchema, { revision: 'r1' }));
  backend.watchScenario.mockReset();
  for (const stream of streams)
    // eslint-disable-next-line @typescript-eslint/require-await
    backend.watchScenario.mockImplementationOnce(async function* () {
      if (stream instanceof Error) throw stream;
      for (const revision of stream) yield { revision };
    });
  backend.watchScenario.mockImplementation(async function* () {
    await new Promise(() => undefined);
    yield { revision: '' };
  });
  const opened = await openScenario('lab', vi.fn());
  const changed = vi.fn();
  const deleted = vi.fn();
  return { changed, deleted, stop: opened.watch(changed, deleted) };
}

describe('the scenario watch', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('hears a change that brings back the revision this tab has', async () => {
    const { changed } = await watching(['r1', 'r2', 'r1']);
    await vi.waitFor(() => {
      expect(changed).toHaveBeenCalledTimes(2);
    });
  });

  it('opens again after the stream is cut, and hears what changed meanwhile', async () => {
    vi.useFakeTimers();
    const { changed, deleted } = await watching(['r1'], new ConnectError('down', Code.Unavailable), ['r2']);
    await vi.advanceTimersByTimeAsync(REOPEN_MS);
    expect(changed).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(REOPEN_MS);
    expect(backend.watchScenario).toHaveBeenCalledTimes(3);
    expect(changed).toHaveBeenCalledOnce();
    expect(deleted).not.toHaveBeenCalled();
  });

  it('ends with the scenario, saying it was deleted', async () => {
    vi.useFakeTimers();
    const { deleted } = await watching(['r1'], new ConnectError('gone', Code.NotFound));
    await vi.advanceTimersByTimeAsync(10 * REOPEN_MS);
    expect(deleted).toHaveBeenCalledOnce();
    expect(backend.watchScenario).toHaveBeenCalledTimes(2);
  });

  it('does not report this tab own save when its event arrives before the save answers', async () => {
    backend.getScenario.mockResolvedValue(create(GetScenarioResponseSchema, { revision: 'r1' }));
    const answer = deferred<{ revision: string }>();
    backend.putTopology.mockReturnValue(answer.promise);
    const own = deferred<undefined>();
    const foreign = deferred<undefined>();
    backend.watchScenario.mockImplementation(async function* () {
      await own.promise;
      yield { revision: 'r2' };
      await foreign.promise;
      yield { revision: 'r3' };
    });
    const opened = await openScenario('lab', vi.fn());
    const changed = vi.fn();
    opened.watch(changed, vi.fn());
    const saving = opened.save(opened.model);
    const settled = () => new Promise((r) => setTimeout(r, 0));
    // The event of the save comes first, then its answer.
    own.resolve(undefined);
    await settled();
    answer.resolve({ revision: 'r2' });
    await saving;
    await settled();
    expect(changed).not.toHaveBeenCalled();
    // A save made elsewhere is reported.
    foreign.resolve(undefined);
    await settled();
    expect(changed).toHaveBeenCalledOnce();
  });
});

describe('the merge of a newer topology', () => {
  it('says whether it changed the canvas, not only the revision', async () => {
    const at = (revision: string, names: string[]) => ({
      topology: create(TopologySchema, { nodes: names.map((name) => ({ id: name, name })) }),
      revision,
    });
    const { topology, revision } = at('r1', ['a']);
    backend.getScenario.mockResolvedValue(
      create(GetScenarioResponseSchema, { scenario: { topology }, revision }),
    );
    const opened = await openScenario('lab', vi.fn());
    expect(opened.rebase(opened.model, at('r2', ['a'])).changed).toBe(false);
    expect(opened.rebase(opened.model, at('r3', ['a', 'b'])).changed).toBe(true);
  });

  it('keeps the identity a bus has in this tab, whatever its name', async () => {
    const topology = create(TopologySchema, { buses: [{ name: 'can-a', kind: 'can' }] });
    backend.getScenario.mockResolvedValue(
      create(GetScenarioResponseSchema, { scenario: { topology }, revision: 'r1' }),
    );
    const opened = await openScenario('lab', vi.fn());
    const renamed = { ...opened.model, buses: opened.model.buses.map((b) => ({ ...b, name: 'can-b' })) };
    const { model } = opened.rebase(renamed, { topology, revision: 'r2' });
    expect(model.buses.map((b) => [b.id, b.name])).toEqual([['can-a', 'can-b']]);
  });
});
