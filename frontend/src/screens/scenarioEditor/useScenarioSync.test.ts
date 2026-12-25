import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { GetScenarioResponseSchema } from '../../api/generated/heracles/v1/management_pb';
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
  controlClient: { status: () => Promise.resolve({ phase: '', failure: '', nodes: [] }) },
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
  const opened = await openScenario('lab');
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
