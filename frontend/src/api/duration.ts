import { create } from '@bufbuild/protobuf';
import { DurationSchema, type Duration } from '@bufbuild/protobuf/wkt';

/*
 * Durations between the wire and the pages, in milliseconds with their fraction: protobuf's own
 * helpers round to a whole millisecond, which would turn a delay of 400 us into none.
 */

/** A wire duration in milliseconds. */
export function msOf(d: Duration): number {
  return Number(d.seconds) * 1000 + d.nanos / 1e6;
}

/** Milliseconds as a wire duration, to the nanosecond. */
export function durationOf(ms: number): Duration {
  const seconds = Math.trunc(ms / 1000);
  return create(DurationSchema, { seconds: BigInt(seconds), nanos: Math.round((ms - seconds * 1000) * 1e6) });
}
