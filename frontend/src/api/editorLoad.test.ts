import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { StatusResponseSchema } from './generated/heracles/v1/control_pb';
import { GetScenarioResponseSchema } from './generated/heracles/v1/management_pb';

// The backend clients, with no List: opening one scenario never reads the others.
const backend = vi.hoisted(() => ({
  management: {
    getScenario: vi.fn(),
    listNodeTypes: vi.fn(() => Promise.resolve({ types: [] })),
    listNodeSignals: vi.fn(() => Promise.resolve({ nodes: [] })),
    listProtocolTypes: vi.fn(() => Promise.resolve({ types: [] })),
  },
  control: { status: vi.fn() },
}));
vi.mock('./client', async (real) => ({
  ...(await real<typeof import('./client')>()),
  managementClient: backend.management,
  controlClient: backend.control,
}));

const { editorApi } = await import('./topology');

describe('opening the editor', () => {
  beforeEach(() => {
    backend.control.status.mockResolvedValue(create(StatusResponseSchema, { phase: 'running' }));
  });

  it('reads the scenario with its revision, and its phase from Status', async () => {
    backend.management.getScenario.mockResolvedValue(
      create(GetScenarioResponseSchema, {
        scenario: { name: 'Lab', icon: 'Gauge', topology: { nodes: [{ id: 'a', name: 'a' }] } },
        revision: 'r1',
      }),
    );
    const opened = await editorApi.load('lab');
    expect(opened?.scenario).toEqual({ id: 'lab', name: 'Lab', icon: 'Gauge' });
    expect(opened?.run.phase).toBe('running');
    expect(opened?.model.nodes.map((n) => n.node.name)).toEqual(['a']);
    expect(await opened?.revision()).toBe('r1');
  });

  it('finds no scenario when none has or can have the id, and passes any other failure on', async () => {
    backend.management.getScenario.mockRejectedValue(new ConnectError('no such scenario', Code.NotFound));
    expect(await editorApi.load('ghost')).toBeUndefined();
    const invalid = new ConnectError('invalid scenario id "a b"', Code.InvalidArgument);
    backend.management.getScenario.mockRejectedValue(invalid);
    backend.control.status.mockRejectedValue(invalid);
    expect(await editorApi.load('a b')).toBeUndefined();
    backend.management.getScenario.mockRejectedValue(
      new ConnectError('source is not valid', Code.FailedPrecondition),
    );
    await expect(editorApi.load('broken')).rejects.toMatchObject({ failure: 'refused' });
  });

  it('fails when the protocol library cannot be read, rather than opening without it', async () => {
    backend.management.getScenario.mockResolvedValue(create(GetScenarioResponseSchema, { scenario: {} }));
    backend.management.listProtocolTypes.mockRejectedValueOnce(new ConnectError('gone', Code.Internal));
    await expect(editorApi.load('lab')).rejects.toThrow('gone');
  });
});
