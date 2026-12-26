import { describe, expect, it, vi } from 'vitest';
import type { VMImage } from './types';
import { createUploads, type SendFile } from './uploads';

const row = (name: string): VMImage => ({
  name,
  format: 'qcow2',
  formatText: 'qcow2 v3',
  usableAs: ['disk'],
  sizeBytes: 10,
  modifiedAt: '2026-12-26T10:00:00Z',
});

/** A file that is sent when the test says so. */
function pending() {
  let progress: (share: number) => void = () => undefined;
  let end: (e?: Error) => void = () => undefined;
  const send: SendFile = (report, signal) =>
    new Promise((resolve, reject) => {
      progress = report;
      end = (e) => {
        if (e) reject(e);
        else resolve(undefined);
      };
      signal.addEventListener('abort', () => {
        reject(new DOMException('Cancelled', 'AbortError'));
      });
    });
  return {
    send,
    progress: (share: number) => {
      progress(share);
    },
    end: (e?: Error) => {
      end(e);
    },
  };
}

describe('createUploads', () => {
  it('follows each upload to its end, apart from the others', async () => {
    const uploads = createUploads();
    const told = vi.fn();
    const forget = uploads.subscribe(told);
    const [a, b] = [pending(), pending()];
    const first = uploads.start(row('a'), a.send);
    const second = uploads.start(row('b'), b.send);
    a.progress(0.5);
    expect(uploads.list().map((u) => [u.row.name, u.share])).toEqual([
      ['a', 0.5],
      ['b', 0],
    ]);
    a.end();
    expect(await first).toBe('sent');
    expect(uploads.list().map((u) => u.row.name)).toEqual(['b']);
    forget();
    const times = told.mock.calls.length;
    uploads.cancel('b');
    expect(await second).toBe('cancelled');
    expect(told).toHaveBeenCalledTimes(times);
    expect(uploads.list()).toEqual([]);
  });

  it('rejects with the reason of a failure, and forgets the upload', async () => {
    const uploads = createUploads();
    const a = pending();
    const sent = uploads.start(row('a'), a.send);
    a.end(new Error('The disk is full.'));
    await expect(sent).rejects.toThrow('The disk is full.');
    expect(uploads.list()).toEqual([]);
    // Nothing runs under that name: nothing to cancel.
    uploads.cancel('a');
  });
});
