import { describe, expect, it } from 'vitest';
import {
  entryIds,
  mapEntries,
  pendingRestart,
  showValue,
  toUpdate,
  withDraft,
  withMapLists,
  withoutDrafts,
  type Drafts,
} from './drafts';

const SAVED = withMapLists({
  'deployment.stop_timeout': '5s',
  'deployment.bind_mount_allowlist': [],
  'hardware.ports.uplink-a': 'enp3s0',
  'hardware.ports.uplink-b': 'enp4s0',
  'deployment.images.network.build_args.FRR_VERSION': 'frr-10.7.0',
});
const NONE: Drafts = new Map();

describe('drafts', () => {
  it('drops a draft that goes back to the saved value', () => {
    const d = withDraft(SAVED, NONE, 'deployment.stop_timeout', '10s');
    expect(d.get('deployment.stop_timeout')).toBe('10s');
    expect(withDraft(SAVED, d, 'deployment.stop_timeout', '5s').size).toBe(0);
    expect(withDraft(SAVED, NONE, 'deployment.bind_mount_allowlist', []).size).toBe(0);
  });

  it('builds scalar, list and removal updates', () => {
    let d = withDraft(SAVED, NONE, 'deployment.stop_timeout', '10s');
    d = withDraft(SAVED, d, 'deployment.bind_mount_allowlist', ['/srv/data']);
    d = withDraft(SAVED, d, 'deployment.images.network.build_args.FRR_VERSION', null);
    expect(toUpdate(d, SAVED)).toEqual({
      updates: { 'deployment.stop_timeout': '10s' },
      listUpdates: { 'deployment.bind_mount_allowlist': ['/srv/data'] },
      removals: ['deployment.images.network.build_args.FRR_VERSION'],
    });
  });

  it('lists the entry ids under a prefix, saved ones first', () => {
    const d = withDraft(SAVED, NONE, 'deployment.images.network.build_args.EXTRA', 'x');
    expect(entryIds(SAVED, d, 'deployment.images.network.build_args.')).toEqual(['FRR_VERSION', 'EXTRA']);
    expect(withoutDrafts(d, ['deployment.images.']).size).toBe(0);
  });

  it('expands a hardware map list into entry updates and removals', () => {
    expect(mapEntries(SAVED, 'hardware.ports')).toEqual(['uplink-a=enp3s0', 'uplink-b=enp4s0']);
    const d = withDraft(SAVED, NONE, 'hardware.ports', ['uplink-a=enp5s0', 'lab=wlan0']);
    expect(toUpdate(d, SAVED)).toEqual({
      updates: { 'hardware.ports.uplink-a': 'enp5s0', 'hardware.ports.lab': 'wlan0' },
      listUpdates: {},
      removals: ['hardware.ports.uplink-b'],
    });
  });

  it('lists the keys waiting for a restart, a map once', () => {
    const running = withMapLists({
      ...SAVED,
      'deployment.stop_timeout': '3s',
      'hardware.ports.uplink-b': 'eth9',
    });
    expect(pendingRestart(SAVED, running)).toEqual(['deployment.stop_timeout', 'hardware.ports']);
  });

  it('shows values in words', () => {
    expect(showValue(undefined)).toBe('not set');
    expect(showValue([])).toBe('empty list');
    expect(showValue(['a', 'b'])).toBe('a, b');
    expect(showValue('')).toBe('empty');
  });
});
