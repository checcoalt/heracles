import { describe, expect, it } from 'vitest';
import {
  containerStatus,
  imageLabel,
  imageOf,
  isDangling,
  matches,
  ownedBy,
  runsFor,
  shortDigest,
  summarize,
} from './inventory';
import { SAMPLE_INVENTORY } from './sampleInventory';
import type { HostContainer, HostImage } from './types';

const GIB = 1024 ** 3;

describe('inventory', () => {
  it('counts what a prune takes per kind', () => {
    const s = summarize(SAMPLE_INVENTORY);
    // A scenario's stopped nodes and its networks stay, whichever Heracles runs it.
    expect(s.containers).toMatchObject({ count: 8, prunable: 1 });
    expect(s.images).toMatchObject({ count: 8, prunable: 3 });
    expect(s.networks).toMatchObject({ count: 11, sizeBytes: null, reclaimableBytes: null, prunable: 2 });
    expect(s.buildCache).toMatchObject({ prunable: null, reclaimableBytes: 11.1 * GIB });
  });

  it('finds the image a reference names, latest when it names no tag', () => {
    const { images } = SAMPLE_INVENTORY;
    const [qemu] = images;
    const mine = { ...images[1], id: 'mine', tags: ['localhost:5000/net:latest'] } as HostImage;
    expect(imageOf('heracles/qemu-runner:latest', images)).toBe(qemu);
    expect(imageOf('heracles/qemu-runner', images)).toBe(qemu);
    expect(imageOf('localhost:5000/net', [mine])).toBe(mine);
    // Docker lists an image of its own registry without the registry.
    expect(imageOf('docker.io/heracles/qemu-runner:latest', images)).toBe(qemu);
    expect(imageOf('heracles/qemu-runner:2', images)).toBeUndefined();
  });

  it("takes the sizes from the daemon's totals, not from the sum of the rows", () => {
    const s = summarize({ ...SAMPLE_INVENTORY, imageSpace: { sizeBytes: 500, reclaimableBytes: 200 } });
    expect(s.images).toMatchObject({ sizeBytes: 500, reclaimableBytes: 200 });
    expect(s.volumes.prunable).toBe(2);
  });

  it('maps Docker states to badges, never claiming a failure for a plain exit', () => {
    expect(containerStatus('exited')).toBe('stopped');
    expect(containerStatus('created')).toBe('stopped');
    expect(containerStatus('restarting')).toBe('degraded');
    expect(containerStatus('dead')).toBe('failed');
    expect(containerStatus('removing')).toBe('unknown');
  });

  it('names an image by every tag it has', () => {
    const [tagged, , dangling] = SAMPLE_INVENTORY.images;
    if (!tagged || !dangling) throw new Error('the sample has no such images');
    expect(isDangling(dangling)).toBe(true);
    expect(imageLabel(dangling)).toBe('Untagged');
    expect(imageLabel({ ...tagged, tags: ['a:1', 'b:1'] })).toBe('a:1, b:1');
    expect(shortDigest('sha256:0be3a87f51c4a2ff')).toBe('0be3a87f51c4');
  });

  it('filters by text and owner', () => {
    expect(matches('', 'x')).toBe(true);
    expect(matches('plc', 'heracles-dam-testbed-plc1')).toBe(true);
    expect(matches('kali', 'postgres', undefined)).toBe(false);
    expect(ownedBy('heracles', true)).toBe(true);
    expect(ownedBy('other', true)).toBe(false);
  });

  it('flags the containers of a running scenario, stopped nodes included', () => {
    const running = new Set(['dam-testbed']);
    const byName = (n: string): HostContainer => {
      const c = SAMPLE_INVENTORY.containers.find((x) => x.name === n);
      if (!c) throw new Error(`no sample container ${n}`);
      return c;
    };
    expect(runsFor(byName('heracles-dam-testbed-plc1'), running)).toBe(true);
    expect(runsFor(byName('heracles-dam-testbed-attacker'), running)).toBe(true);
    expect(runsFor(byName('postgres-dev'), running)).toBe(false);
    expect(runsFor(byName('heracles-swat-stage1-plc1'), running)).toBe(false);
  });
});
