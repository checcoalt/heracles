import { create } from '@bufbuild/protobuf';
import { describe, expect, it, vi } from 'vitest';
import { Phase, StatusResponseSchema } from './generated/heracles/v1/control_pb';

const control = vi.hoisted(() => ({ status: vi.fn(), list: vi.fn() }));
vi.mock('./client', async (real) => ({
  ...(await real<typeof import('./client')>()),
  controlClient: control,
}));

const { runApi } = await import('./run');

describe('the state of a scenario', () => {
  it.each([
    [{ phase: Phase.STOPPED }, { phase: 'stopped', nodes: [] }],
    [
      { phase: Phase.FAILED, failure: 'image not found' },
      { phase: 'failed', failure: 'image not found', nodes: [] },
    ],
    [{ phase: Phase.PAUSED }, { phase: 'paused', nodes: [] }],
  ])('reads %o without listing the library', async (status, want) => {
    control.status.mockResolvedValue(create(StatusResponseSchema, status));
    expect(await runApi.state('lab')).toEqual(want);
    expect(control.list).not.toHaveBeenCalled();
  });
});
