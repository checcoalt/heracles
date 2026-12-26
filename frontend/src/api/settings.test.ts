import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { controlClient } from './client';
import { ConfigViewSchema, PutConfigResponseSchema } from './generated/heracles/v1/control_pb';
import { refusedKey, settingsApi, snapshotFromWire } from './settings';

describe('snapshotFromWire', () => {
  it('reads scalars and lists under one set of keys, and the ARGs of each image', () => {
    const s = snapshotFromWire(
      create(ConfigViewSchema, {
        saved: {
          values: { 'deployment.stop_timeout': '10s', 'hardware.ports.uplink-a': 'enp3s0' },
          lists: { 'deployment.bind_mount_allowlist': { items: ['/srv/data'] } },
        },
        running: { values: { 'deployment.stop_timeout': '5s' } },
        buildArgs: [
          { image: 'network', args: [{ name: 'FRR_VERSION', defaultValue: '10.7.1' }, { name: 'BASE' }] },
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
          image: 'network',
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

describe('settingsApi.save', () => {
  const update = { updates: { 'logging.level': 'debug' }, listUpdates: {}, removals: [] };
  afterEach(() => vi.restoreAllMocks());

  it('shows what the save answers, without another read that could fail', async () => {
    vi.spyOn(controlClient, 'putConfig').mockResolvedValue(
      create(PutConfigResponseSchema, { config: { saved: { values: { 'logging.level': 'debug' } } } }),
    );
    const read = vi.spyOn(controlClient, 'getConfig').mockRejectedValue(new Error('gone'));
    expect((await settingsApi.save(update)).saved).toEqual({ 'logging.level': 'debug' });
    expect(read).not.toHaveBeenCalled();
  });

  it('names the setting a refusal quotes', async () => {
    vi.spyOn(controlClient, 'putConfig').mockRejectedValue(
      new ConnectError('config: paths.scenarios_dir: no such file', Code.InvalidArgument),
    );
    await expect(settingsApi.save(update)).rejects.toMatchObject({
      name: 'ConfigRejectedError',
      key: 'paths.scenarios_dir',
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
