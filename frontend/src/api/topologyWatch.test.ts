import { create } from '@bufbuild/protobuf';
import { describe, expect, it, vi } from 'vitest';
import { GetScenarioResponseSchema, ScenarioSourcePart } from './generated/heracles/v1/management_pb';
import { TopologySchema } from './generated/heracles/v1/topology_pb';

// The backend client, driven by each test: the order of a save's answer and its watch event.
const backend = vi.hoisted(() => ({
  putTopology: vi.fn(),
  getScenario: vi.fn(),
  watchScenario: vi.fn(),
  listNodeTypes: vi.fn(() => Promise.resolve({ types: [] })),
  listNodeSignals: vi.fn(() => Promise.resolve({ nodes: [] })),
  listProtocolTypes: vi.fn(() => Promise.resolve({ types: [] })),
}));
vi.mock('./client', async (real) => ({
  ...(await real<typeof import('./client')>()),
  managementClient: backend,
  controlClient: { status: () => Promise.resolve({ phase: '', failure: '', nodes: [] }) },
}));

const { openScenario } = await import('./topology');

/** A promise and the function that resolves it. */
function deferred<T>() {
  let resolve: (v: T) => void = () => undefined;
  const promise = new Promise<T>((r) => (resolve = r));
  return { promise, resolve };
}

describe('the scenario watch', () => {
  it('does not report this tab own save when its event arrives before the save answers', async () => {
    backend.getScenario.mockResolvedValue(create(GetScenarioResponseSchema, { revision: 'r1' }));
    const answer = deferred<{ revision: string }>();
    backend.putTopology.mockReturnValue(answer.promise);
    const event = deferred<undefined>();
    backend.watchScenario.mockImplementation(async function* () {
      await event.promise;
      yield { revision: 'r2', parts: [ScenarioSourcePart.DESCRIPTOR] };
      yield { revision: 'r3', parts: [ScenarioSourcePart.DESCRIPTOR] };
    });
    const opened = await openScenario('lab');
    const changed = vi.fn();
    opened.watch(changed);
    const saving = opened.save(opened.model);
    // The event of the save comes first, then its answer.
    event.resolve(undefined);
    await new Promise((r) => setTimeout(r, 0));
    answer.resolve({ revision: 'r2' });
    await saving;
    await vi.waitFor(() => {
      expect(changed).toHaveBeenCalled();
    });
    // Only the save made elsewhere is reported.
    expect(changed.mock.calls.map((c) => c[0] as string)).toEqual(['r3']);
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
    const opened = await openScenario('lab');
    expect(opened.rebase(opened.model, at('r2', ['a'])).changed).toBe(false);
    expect(opened.rebase(opened.model, at('r3', ['a', 'b'])).changed).toBe(true);
  });
});
