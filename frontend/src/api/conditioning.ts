import { msOf } from './duration';
import type { LinkConditioning } from './generated/heracles/v1/topology_pb';

/**
 * What one direction of a wired link does to its frames; an absent field is "none", so an empty
 * object is a clean direction.
 */
export interface Conditioning {
  /** Fixed latency added to every frame. */
  delayMs?: number;
  /** Random variation around the delay; it needs a delay. */
  jitterMs?: number;
  /** Probability, 0 to 100, that a frame is dropped. */
  lossPercent?: number;
  /** Probability, 0 to 100, that a frame has a bit flipped. */
  corruptPercent?: number;
  /** Bandwidth cap; absent is line rate. */
  rateBitsPerSec?: number;
}

/** A direction of a wire link's conditioning; undefined when it does nothing. */
export function conditioningFromWire(c: LinkConditioning | undefined): Conditioning | undefined {
  if (!c) return undefined;
  const out: Conditioning = {
    ...(c.delay && msOf(c.delay) > 0 && { delayMs: msOf(c.delay) }),
    ...(c.jitter && msOf(c.jitter) > 0 && { jitterMs: msOf(c.jitter) }),
    ...(c.lossPercent > 0 && { lossPercent: c.lossPercent }),
    ...(c.corruptPercent > 0 && { corruptPercent: c.corruptPercent }),
    ...(c.rateBitsPerSec > 0n && { rateBitsPerSec: Number(c.rateBitsPerSec) }),
  };
  return Object.keys(out).length > 0 ? out : undefined;
}
