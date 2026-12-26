import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { Phase, StatusResponseSchema } from './generated/heracles/v1/control_pb';
import {
  GetScenarioResponseSchema,
  ListNodeSignalsResponseSchema,
  SignalDirection,
} from './generated/heracles/v1/management_pb';
import { NodeTypeSchema } from './generated/heracles/v1/topology_pb';

// The backend clients, with no List: opening one scenario never reads the others.
const backend = vi.hoisted(() => ({
  management: {
    getScenario: vi.fn(),
    listNodeTypes: vi.fn(() => Promise.resolve({ types: [] })),
    listNodeSignals: vi.fn(),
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
    backend.control.status.mockResolvedValue(create(StatusResponseSchema, { phase: Phase.RUNNING }));
  });

  it('reads the scenario with its revision, and its phase from Status', async () => {
    backend.management.getScenario.mockResolvedValue(
      create(GetScenarioResponseSchema, {
        scenario: { name: 'Lab', icon: 'Gauge', topology: { nodes: [{ id: 'a', name: 'a' }] } },
        revision: 'r1',
      }),
    );
    const opened = await editorApi.load('lab', vi.fn());
    expect(opened?.scenario).toEqual({ id: 'lab', name: 'Lab', icon: 'Gauge' });
    expect(opened?.run.phase).toBe('running');
    expect(opened?.model.nodes.map((n) => n.node.name)).toEqual(['a']);
    expect(await opened?.revision()).toBe('r1');
  });

  it('saves a type of the scenario to My nodes, and gives it as the library offers it', async () => {
    backend.management.getScenario.mockResolvedValue(create(GetScenarioResponseSchema, { scenario: {} }));
    const adopt = vi.fn(() => Promise.resolve());
    const opened = await editorApi.load('lab', adopt);
    const type = create(NodeTypeSchema, { id: 'probe', node: { runtime: 'image', ui: { label: 'Probe' } } });
    expect(await opened?.saveType(type)).toMatchObject({ id: 'probe', name: 'Probe', custom: true });
    expect(adopt).toHaveBeenCalledWith(type);
    adopt.mockRejectedValueOnce(new Error('taken'));
    await expect(opened?.saveType(type)).rejects.toThrow('taken');
  });

  it('opens without its signals, which are read apart: by node id, the memory of a PLC beside the field bus, and why a node has none', async () => {
    backend.management.getScenario.mockResolvedValue(
      create(GetScenarioResponseSchema, {
        scenario: { topology: { nodes: [{ id: 'id-plc', name: 'plc' }, { name: 'tank' }] } },
      }),
    );
    const opened = await editorApi.load('lab', vi.fn());
    expect(backend.management.listNodeSignals).not.toHaveBeenCalled();
    backend.management.listNodeSignals.mockResolvedValue(
      create(ListNodeSignalsResponseSchema, {
        nodes: [
          {
            node: 'plc',
            signals: [
              { name: 'level', direction: SignalDirection.INPUT, address: '%ID0' },
              { name: 'valve', direction: SignalDirection.OUTPUT },
              { name: 'count', direction: SignalDirection.MEMORY, address: '%MD0' },
            ],
          },
          { node: 'tank', error: 'files/tank.py does not exist' },
        ],
      }),
    );
    expect(await opened?.signals()).toEqual(
      new Map([
        [
          'id-plc',
          {
            list: [
              { name: 'level', output: false, address: '%ID0' },
              { name: 'valve', output: true },
            ],
            memory: [{ name: 'count', address: '%MD0' }],
          },
        ],
        ['tank', { list: [], error: 'files/tank.py does not exist' }],
      ]),
    );
    backend.management.listNodeSignals.mockRejectedValue(
      new ConnectError('Docker is not reachable', Code.Unavailable),
    );
    await expect(opened?.signals()).rejects.toMatchObject({ message: 'Docker is not reachable' });
  });

  it('finds no scenario when none has or can have the id, and passes any other failure on', async () => {
    backend.management.getScenario.mockRejectedValue(new ConnectError('no such scenario', Code.NotFound));
    expect(await editorApi.load('ghost', vi.fn())).toBeUndefined();
    const invalid = new ConnectError('invalid scenario id "a b"', Code.InvalidArgument);
    backend.management.getScenario.mockRejectedValue(invalid);
    backend.control.status.mockRejectedValue(invalid);
    expect(await editorApi.load('a b', vi.fn())).toBeUndefined();
    backend.management.getScenario.mockRejectedValue(
      new ConnectError('source is not valid', Code.FailedPrecondition),
    );
    await expect(editorApi.load('broken', vi.fn())).rejects.toMatchObject({ failure: 'refused' });
  });

  it('fails when the protocol library cannot be read, rather than opening without it', async () => {
    backend.management.getScenario.mockResolvedValue(create(GetScenarioResponseSchema, { scenario: {} }));
    backend.management.listProtocolTypes.mockRejectedValueOnce(new ConnectError('gone', Code.Internal));
    await expect(editorApi.load('lab', vi.fn())).rejects.toThrow('gone');
  });
});
