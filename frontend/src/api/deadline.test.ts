import { createClient, createRouterTransport } from '@connectrpc/connect';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { readsAnswerInTime } from './deadline';
import { toApiError } from './errors';
import { ControlService } from './generated/heracles/v1/control_pb';

/** A backend that takes `ms` to answer any of the calls below, and says which ones it saw cancelled. */
function backend(ms: number) {
  const cancelled: string[] = [];
  const answer =
    (name: string) =>
    async (_: unknown, { signal }: { signal: AbortSignal }) => {
      const onAbort = () => cancelled.push(name);
      signal.addEventListener('abort', onAbort);
      await new Promise((resolve) => window.setTimeout(resolve, ms));
      signal.removeEventListener('abort', onAbort);
      return {};
    };
  const transport = createRouterTransport(
    ({ service }) => {
      service(ControlService, {
        list: answer('list'),
        listDockerResources: answer('docker'),
        listSnapshots: answer('snapshots'),
        pause: answer('pause'),
      });
    },
    { transport: { interceptors: [readsAnswerInTime] } },
  );
  return { client: createClient(ControlService, transport), cancelled };
}

describe('readsAnswerInTime', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('gives up on a read after 30 seconds, says why and cancels it', async () => {
    const { client, cancelled } = backend(60_000);
    const failure = client.list({}).then(
      () => 'answered',
      (e: unknown) => toApiError(e).message,
    );
    await vi.advanceTimersByTimeAsync(30_000);
    expect(await failure).toBe('The backend did not answer within 30 seconds.');
    expect(cancelled).toEqual(['list']);
  });

  it('takes an answer that comes in time, and leaves no timer behind', async () => {
    const { client } = backend(20_000);
    const answer = client.list({});
    await vi.advanceTimersByTimeAsync(20_000);
    expect(await answer).toBeTruthy();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('waits for a command, and for the reads that are slow by nature', async () => {
    const { client, cancelled } = backend(60_000);
    const answers = Promise.all([client.pause({}), client.listDockerResources({}), client.listSnapshots({})]);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(await answers).toHaveLength(3);
    expect(cancelled).toEqual([]);
  });

  it('leaves a read its caller cancels to the caller', async () => {
    const { client } = backend(60_000);
    const mine = new AbortController();
    const failure = client.list({}, { signal: mine.signal }).catch((e: unknown) => toApiError(e).message);
    mine.abort();
    expect(await failure).not.toContain('30 seconds');
  });
});
