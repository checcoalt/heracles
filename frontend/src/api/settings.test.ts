import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { GetConfigResponseSchema } from './generated/heracles/v1/control_pb';
import { refusedKey, snapshotFromWire } from './settings';

const WIRE = create(GetConfigResponseSchema, {
  config: {
    deployment: {
      stopTimeout: '10s',
      pullAlways: false,
      defaultPidsLimit: 2048n,
      bindMountAllowlist: ['/srv/data'],
      buildArgs: [
        {
          image: 'frr',
          args: [
            {
              name: 'FRR_VERSION',
              value: '10.7.2',
              defaultValue: '10.7.1',
              hasDefault: true,
              overridden: true,
              declared: true,
            },
            { name: 'DEBIAN', value: '13', defaultValue: '13', hasDefault: true, declared: true },
            { name: 'BASE', value: '', declared: true },
            { name: 'TYPO', value: 'x', overridden: true },
          ],
        },
        { image: 'qemu', error: 'Dockerfile not found' },
      ],
    },
    hardware: { ports: { 'uplink-a': 'enp3s0' } },
  },
  running: {
    deployment: { stopTimeout: '5s' },
  },
});

describe('snapshotFromWire', () => {
  const s = snapshotFromWire(WIRE);

  it('flattens scalars, lists and maps to dotted keys as text, defaults included', () => {
    expect(s.saved['deployment.stop_timeout']).toBe('10s');
    expect(s.saved['deployment.pull_always']).toBe('false');
    expect(s.saved['deployment.default_pids_limit']).toBe('2048');
    expect(s.saved['deployment.bind_mount_allowlist']).toEqual(['/srv/data']);
    expect(s.saved['hardware.ports.uplink-a']).toBe('enp3s0');
    expect(s.saved['deployment.runner_image']).toBe('');
    expect(s.running['deployment.stop_timeout']).toBe('5s');
  });

  it('keeps only overridden build arguments as keys, and lists the declared ones per image', () => {
    expect(s.saved['deployment.build_args.frr.FRR_VERSION']).toBe('10.7.2');
    expect(s.saved['deployment.build_args.frr.TYPO']).toBe('x');
    expect('deployment.build_args.frr.DEBIAN' in s.saved).toBe(false);
    expect(s.images).toEqual([
      {
        image: 'frr',
        args: [
          { name: 'FRR_VERSION', defaultValue: '10.7.1' },
          { name: 'DEBIAN', defaultValue: '13' },
          { name: 'BASE', defaultValue: undefined },
        ],
      },
      { image: 'qemu', args: [], error: 'Dockerfile not found' },
    ]);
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
