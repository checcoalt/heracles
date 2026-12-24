import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { GetConfigResponseSchema } from './generated/heracles/v1/control_pb';
import { refusedKey, snapshotFromWire } from './settings';

describe('snapshotFromWire', () => {
  it('reads scalars and lists under one set of keys, and the ARGs of each image', () => {
    const s = snapshotFromWire(
      create(GetConfigResponseSchema, {
        config: {
          values: { 'deployment.stop_timeout': '10s', 'hardware.ports.uplink-a': 'enp3s0' },
          lists: { 'deployment.bind_mount_allowlist': { items: ['/srv/data'] } },
        },
        running: { values: { 'deployment.stop_timeout': '5s' } },
        buildArgs: [
          { image: 'frr', args: [{ name: 'FRR_VERSION', defaultValue: '10.7.1' }, { name: 'BASE' }] },
          { image: 'qemu', error: 'Dockerfile not found' },
        ],
      }),
    );
    expect(s).toEqual({
      saved: {
        'deployment.stop_timeout': '10s',
        'hardware.ports.uplink-a': 'enp3s0',
        'deployment.bind_mount_allowlist': ['/srv/data'],
      },
      running: { 'deployment.stop_timeout': '5s' },
      images: [
        {
          image: 'frr',
          args: [
            { name: 'FRR_VERSION', defaultValue: '10.7.1' },
            { name: 'BASE', defaultValue: undefined },
          ],
        },
        { image: 'qemu', args: [], error: 'Dockerfile not found' },
      ],
    });
  });
});

describe('refusedKey', () => {
  it('finds the dotted key a refusal quotes', () => {
    expect(refusedKey('config: deployment.stop_timeout: time: invalid duration "5x"')).toBe(
      'deployment.stop_timeout',
    );
    expect(refusedKey('config: save failed')).toBeUndefined();
  });
});
