import { Code, ConnectError } from '@connectrpc/connect';
import { Dependency, DependencyUnavailableSchema } from './generated/heracles/v1/control_pb';
import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { dockerIsDown, inventoryFromWire } from './docker';
import { ListDockerResourcesResponseSchema } from './generated/heracles/v1/control_pb';

describe('inventoryFromWire', () => {
  it('turns seconds into ISO times and 64-bit sizes into numbers', () => {
    const inv = inventoryFromWire(
      create(ListDockerResourcesResponseSchema, {
        containers: [
          {
            id: 'c1',
            name: 'plc-1',
            image: 'heracles/openplc',
            state: 'running',
            status: 'Up 2 hours',
            createdAt: 1_797_000_000n,
            isHeracles: true,
            sizeBytes: 2048n,
          },
        ],
        images: [
          {
            id: 'sha256:aa',
            repository: 'heracles/openplc',
            tag: 'latest',
            sizeBytes: 900n,
            createdAt: 1_797_000_000n,
            isHeracles: true,
            inUse: true,
          },
        ],
        volumes: [{ name: 'data', driver: 'local', sizeBytes: 10n, inUse: false, isHeracles: false }],
        networks: [
          {
            id: 'n1',
            name: 'swat',
            driver: 'bridge',
            isHeracles: true,
            inUse: true,
            scenarioId: 'swat-stage1',
          },
        ],
        buildCache: { records: 3, sizeBytes: 500n, reclaimableBytes: 200n },
      }),
    );
    expect(inv.containers[0]).toMatchObject({
      id: 'c1',
      state: 'running',
      createdAt: new Date(1_797_000_000_000).toISOString(),
      sizeBytes: 2048,
    });
    expect(inv.images[0]?.inUse).toBe(true);
    expect(inv.volumes[0]).toEqual({
      name: 'data',
      driver: 'local',
      sizeBytes: 10,
      inUse: false,
      isHeracles: false,
    });
    expect(inv.networks[0]).toMatchObject({ name: 'swat', inUse: true, scenarioId: 'swat-stage1' });
    // A resource Heracles did not label names no scenario and no node.
    expect(inv.containers[0]).not.toHaveProperty('scenarioId');
    expect(inv.volumes[0]).not.toHaveProperty('scenarioId');
    expect(inv.buildCache).toEqual({ records: 3, sizeBytes: 500, reclaimableBytes: 200 });
  });

  it('shows a container state it does not know as stopped, and an absent build cache as empty', () => {
    const inv = inventoryFromWire(
      create(ListDockerResourcesResponseSchema, { containers: [{ id: 'c', state: 'hibernating' }] }),
    );
    expect(inv.containers[0]?.state).toBe('exited');
    expect(inv.buildCache).toEqual({ records: 0, sizeBytes: 0, reclaimableBytes: 0 });
  });
});

describe('dockerIsDown', () => {
  it('is true only for the detail that names Docker', () => {
    const detail = { desc: DependencyUnavailableSchema, value: { dependency: Dependency.DOCKER } };
    expect(dockerIsDown(new ConnectError('no socket', Code.Unavailable, undefined, [detail]))).toBe(true);
    // A backend that is shutting down is Unavailable too, without the detail.
    expect(dockerIsDown(new ConnectError('shutting down', Code.Unavailable))).toBe(false);
    expect(dockerIsDown(new ConnectError('daemon said no', Code.Internal))).toBe(false);
    expect(dockerIsDown(new Error('boom'))).toBe(false);
  });
});
