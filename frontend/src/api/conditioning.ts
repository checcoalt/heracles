import { create } from '@bufbuild/protobuf';
import { durationOf, msOf } from './duration';
import { LinkSchema, type Link, type LinkConditioning } from './generated/heracles/v1/topology_pb';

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

/** A link between two interfaces, by node and interface name, and what it does to its frames. */
export interface ConditionedLink {
  a: { node: string; iface: string };
  b: { node: string; iface: string };
  /** What each direction of a wired link does to its frames; absent is clean. */
  aToB?: Conditioning;
  bToA?: Conditioning;
}

/** A wired link of a deployed scenario: as it was deployed, and with the conditioning in force. */
export interface LiveLink {
  deployed: ConditionedLink;
  current: ConditionedLink;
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

/** A canvas direction of conditioning on the wire. */
export function conditioningToWire(c: Conditioning | undefined): LinkConditioning | undefined {
  if (!c) return undefined;
  return create(LinkSchema, {
    aToB: {
      ...(c.delayMs !== undefined && { delay: durationOf(c.delayMs) }),
      ...(c.jitterMs !== undefined && { jitter: durationOf(c.jitterMs) }),
      lossPercent: c.lossPercent ?? 0,
      corruptPercent: c.corruptPercent ?? 0,
      rateBitsPerSec:
        c.rateBitsPerSec !== undefined && Number.isFinite(c.rateBitsPerSec) && c.rateBitsPerSec > 0
          ? BigInt(Math.round(c.rateBitsPerSec))
          : 0n,
    },
  }).aToB;
}

/** A wire link as the canvas has it; none for one that lacks an end. */
export function linkFromWire(l: Link): ConditionedLink[] {
  if (!l.a || !l.b) return [];
  const aToB = conditioningFromWire(l.aToB);
  const bToA = conditioningFromWire(l.bToA);
  return [
    {
      a: { node: l.a.node, iface: l.a.iface },
      b: { node: l.b.node, iface: l.b.iface },
      ...(aToB && { aToB }),
      ...(bToA && { bToA }),
    },
  ];
}

const FIELDS: readonly (keyof Conditioning)[] = [
  'delayMs',
  'jitterMs',
  'lossPercent',
  'corruptPercent',
  'rateBitsPerSec',
];

/** What the two directions of a wired link do to their frames; an absent one is clean. */
export type Directions = Pick<ConditionedLink, 'aToB' | 'bToA'>;

/** Whether two links do the same to their frames, direction by direction. */
export function sameConditioning(l: Directions, m: Directions): boolean {
  return FIELDS.every(
    (k) => (l.aToB?.[k] ?? 0) === (m.aToB?.[k] ?? 0) && (l.bToA?.[k] ?? 0) === (m.bToA?.[k] ?? 0),
  );
}

/** Whether a link does anything to its frames, in either direction. */
export function isConditioned(l: Directions): boolean {
  return !sameConditioning(l, {});
}
