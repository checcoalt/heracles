import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { conditioningToWire, isConditioned, linkFromWire, sameConditioning } from './conditioning';
import { durationOf } from './duration';
import { LinkSchema } from './generated/heracles/v1/topology_pb';

const ENDS = { a: { node: 'plc-1', iface: 'eth1' }, b: { node: 'sw-1', iface: 'eth2' } };

describe('a link from the wire', () => {
  it('leaves out what a direction does not do, a delay sent as zero included', () => {
    const wire = create(LinkSchema, {
      ...ENDS,
      aToB: { delay: durationOf(0), jitter: durationOf(0), lossPercent: 5 },
      bToA: { delay: durationOf(0), jitter: durationOf(0) },
    });
    expect(linkFromWire(wire)).toEqual([{ ...ENDS, aToB: { lossPercent: 5 } }]);
  });

  it('reads back what it sends', () => {
    const aToB = { delayMs: 20, jitterMs: 1.5, lossPercent: 2, corruptPercent: 0.1, rateBitsPerSec: 64_000 };
    const wire = conditioningToWire(aToB);
    expect(linkFromWire(create(LinkSchema, { ...ENDS, ...(wire && { aToB: wire }) }))).toEqual([
      { ...ENDS, aToB },
    ]);
  });

  it('skips a link that lacks an end', () => {
    expect(linkFromWire(create(LinkSchema, { a: ENDS.a }))).toEqual([]);
  });
});

describe('comparing what links do', () => {
  it('takes an absent direction, an empty one and a zero for the same', () => {
    expect(sameConditioning({}, { aToB: {}, bToA: { delayMs: 0 } })).toBe(true);
    expect(isConditioned({ aToB: { lossPercent: 0 } })).toBe(false);
  });

  it('tells the directions apart', () => {
    expect(sameConditioning({ aToB: { delayMs: 5 } }, { bToA: { delayMs: 5 } })).toBe(false);
    expect(isConditioned({ bToA: { delayMs: 5 } })).toBe(true);
  });
});
