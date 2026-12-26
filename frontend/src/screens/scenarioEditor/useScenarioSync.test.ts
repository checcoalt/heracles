import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { act, renderHook } from '@testing-library/react';
import { useState } from 'react';
import { expect, it, vi } from 'vitest';
import {
  GetScenarioResponseSchema,
  type GetScenarioResponse,
} from '../../api/generated/heracles/v1/management_pb';
import type { CanvasApi, CanvasModel } from './canvas/useCanvas';

// The backend client, driven by the test.
const backend = vi.hoisted(() => ({
  putTopology: vi.fn(),
  getScenario: vi.fn(),
  watchScenario: vi.fn(),
  listNodeTypes: vi.fn(() => Promise.resolve({ types: [] })),
  listProtocolTypes: vi.fn(() => Promise.resolve({ types: [] })),
}));
vi.mock('../../api/client', async (real) => ({
  ...(await real<typeof import('../../api/client')>()),
  managementClient: backend,
  controlClient: { status: () => Promise.resolve({ phase: '', failure: '', nodes: [], links: [] }) },
}));

const { openScenario } = await import('../../api/topology');
const { useScenarioSync } = await import('./useScenarioSync');

it('reads the files again when a refused save merges a change made elsewhere', async () => {
  const at = (revision: string) => create(GetScenarioResponseSchema, { revision });
  backend.getScenario.mockResolvedValueOnce(at('r1')).mockResolvedValue(at('r2'));
  backend.putTopology
    .mockRejectedValueOnce(new ConnectError('stale', Code.Aborted))
    .mockResolvedValue({ revision: 'r3' });
  // The stream reports the two writes as one, after this tab's save.
  let send: () => void = () => undefined;
  const event = new Promise<void>((r) => (send = r));
  backend.watchScenario.mockImplementation(async function* () {
    await event;
    yield { revision: 'r3' };
    await new Promise(() => undefined);
  });
  const opened = await openScenario('lab', vi.fn());
  const filesChanged = vi.fn();
  const engineOf = (model: CanvasModel) =>
    ({
      model,
      gesturing: false,
      adopt: (merged: CanvasModel) => {
        rerender({ engine: engineOf({ ...merged }) });
      },
    }) as unknown as CanvasApi;
  const { result, rerender } = renderHook(({ engine }) => useScenarioSync(opened, engine, filesChanged), {
    initialProps: { engine: engineOf(opened.model) },
  });

  rerender({ engine: engineOf({ ...opened.model }) });
  await act(() => result.current.settle());
  await act(() => result.current.settle());
  expect(
    backend.putTopology.mock.calls.map(([r]) => (r as { expectedRevision: string }).expectedRevision),
  ).toEqual(['r1', 'r2']);
  send();
  await act(() => new Promise((r) => setTimeout(r, 0)));
  expect(filesChanged).toHaveBeenCalledOnce();
});

/** An answer of GetScenario at `revision`, with these nodes. */
const holding = (revision: string, ...names: string[]) =>
  create(GetScenarioResponseSchema, {
    revision,
    scenario: { topology: { nodes: names.map((name) => ({ id: name, name, type: 'historian' })) } },
  });
const tick = () => act(() => new Promise((r) => setTimeout(r, 0)));

it('shows the newest copy when two changes made elsewhere come close together', async () => {
  // Each read is answered with what was saved when it was asked; the last one asked is answered first.
  const copies = [holding('r2', 'hist-1'), holding('r3', 'hist-1', 'hist-2')];
  const waiting: (() => void)[] = [];
  backend.getScenario
    .mockReset()
    .mockResolvedValueOnce(holding('r1'))
    .mockImplementation(() => {
      const copy = copies.shift() ?? holding('r3', 'hist-1', 'hist-2');
      return new Promise<GetScenarioResponse>((r) =>
        waiting.push(() => {
          r(copy);
        }),
      );
    });
  backend.watchScenario.mockImplementation(async function* () {
    yield { revision: 'r2' };
    yield { revision: 'r3' };
    await new Promise(() => undefined);
  });
  const opened = await openScenario('lab', vi.fn());
  const { result, unmount } = renderHook(() => {
    const [model, setModel] = useState(opened.model);
    const engine = { model, gesturing: false, adopt: setModel } as unknown as CanvasApi;
    useScenarioSync(opened, engine, () => undefined);
    return model;
  });
  await tick();
  for (let answer = waiting.pop(); answer; answer = waiting.pop()) {
    answer();
    await tick();
  }
  expect(result.current.nodes.map((n) => n.node.name)).toEqual(['hist-1', 'hist-2']);
  unmount();
});

it('takes no copy older than what this tab saved while it was being read', async () => {
  let answer: () => void = () => undefined;
  backend.getScenario
    .mockReset()
    .mockResolvedValueOnce(holding('r1'))
    .mockReturnValueOnce(
      new Promise<GetScenarioResponse>((r) => {
        answer = () => {
          r(holding('r1'));
        };
      }),
    );
  backend.putTopology.mockReset().mockResolvedValue({ revision: 'r2' });
  const opened = await openScenario('lab', vi.fn());
  const read = opened.latest();
  await opened.save(opened.model);
  answer();
  expect(await read).toBeUndefined();
});
