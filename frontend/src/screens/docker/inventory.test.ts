import { describe, expect, it } from 'vitest';
import {
  afterPrune,
  containerStatus,
  imageLabel,
  isDangling,
  isStopped,
  matches,
  ownedBy,
  runsFor,
  shortDigest,
  summarize,
} from './inventory';
import { SAMPLE_INVENTORY } from './sampleInventory';
import type { HostContainer } from './types';

const MIB = 1024 ** 2;
const GIB = 1024 ** 3;

describe('inventory', () => {
  it('counts what a prune takes per kind', () => {
    const s = summarize(SAMPLE_INVENTORY);
    expect(s.containers).toMatchObject({ count: 8, prunable: 4 });
    expect(s.containers.reclaimableBytes).toBeCloseTo(1.1 * GIB + 210 * MIB + 2.3 * MIB);
    expect(s.images).toMatchObject({ count: 8, prunable: 3 });
    expect(s.networks).toMatchObject({ count: 11, sizeBytes: null, reclaimableBytes: null, prunable: 4 });
    expect(s.buildCache).toMatchObject({ prunable: null, reclaimableBytes: 11.1 * GIB });
  });

  it('ignores a volume size the driver does not report', () => {
    const s = summarize(SAMPLE_INVENTORY);
    expect(s.volumes.reclaimableBytes).toBe(96 * MIB);
    expect(s.volumes.prunable).toBe(2);
  });

  it('keeps only what a prune spares', () => {
    const inv = afterPrune(afterPrune(SAMPLE_INVENTORY, 'containers'), 'networks');
    expect(inv.containers.every((c) => !isStopped(c.state))).toBe(true);
    expect(inv.networks.map((n) => n.name)).toContain('bridge');
    expect(inv.networks.some((n) => n.name === 'kind')).toBe(false);
    const cache = afterPrune(SAMPLE_INVENTORY, 'buildCache').buildCache;
    expect(cache.reclaimableBytes).toBe(0);
    expect(cache.sizeBytes).toBeCloseTo(3.8 * GIB);
  });

  it('maps Docker states to badges, never claiming a failure for a plain exit', () => {
    expect(containerStatus('exited')).toBe('stopped');
    expect(containerStatus('created')).toBe('stopped');
    expect(containerStatus('restarting')).toBe('degraded');
    expect(containerStatus('dead')).toBe('failed');
    expect(containerStatus('removing')).toBe('unknown');
  });

  it('names images as Docker does', () => {
    const dangling = SAMPLE_INVENTORY.images[2];
    expect(dangling && isDangling(dangling)).toBe(true);
    expect(dangling && imageLabel(dangling)).toBe('<none>:<none>');
    expect(shortDigest('sha256:0be3a87f51c4a2ff')).toBe('0be3a87f51c4');
  });

  it('filters by text and owner', () => {
    expect(matches('', 'x')).toBe(true);
    expect(matches('plc', 'heracles-dam-testbed-plc1')).toBe(true);
    expect(matches('kali', 'postgres', undefined)).toBe(false);
    expect(ownedBy('heracles', true)).toBe(true);
    expect(ownedBy('other', true)).toBe(false);
  });

  it('flags only live containers of a running scenario', () => {
    const running = new Set(['dam-testbed']);
    const byName = (n: string): HostContainer => {
      const c = SAMPLE_INVENTORY.containers.find((x) => x.name === n);
      if (!c) throw new Error(`no sample container ${n}`);
      return c;
    };
    expect(runsFor(byName('heracles-dam-testbed-plc1'), running)).toBe(true);
    expect(runsFor(byName('heracles-dam-testbed-device-probe-3f9a'), running)).toBe(false);
    expect(runsFor(byName('heracles-swat-stage1-plc1'), running)).toBe(false);
  });
});
