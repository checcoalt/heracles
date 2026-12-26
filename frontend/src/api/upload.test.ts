import { beforeEach, describe, expect, it, vi } from 'vitest';
import { managementClient, uploadClient } from './client';
import { beginUpload } from './upload';

vi.mock('./client', () => ({
  managementClient: { beginUpload: vi.fn(), commitUpload: vi.fn(), abortUpload: vi.fn() },
  uploadClient: { appendUpload: vi.fn() },
}));

const begin = vi.mocked(managementClient.beginUpload);
const append = vi.mocked(uploadClient.appendUpload);
const commit = vi.mocked(managementClient.commitUpload);
const abort = vi.mocked(managementClient.abortUpload);
const target = { case: 'scenarioImport', value: { scenarioId: 'copy' } } as const;
const file = () => new File(['hello'], 'copy.tar.gz');

describe('beginUpload', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    begin.mockResolvedValue({ uploadId: 'u1', chunkBytes: 2n } as never);
    append.mockResolvedValue({} as never);
    commit.mockResolvedValue({ ignoredFiles: ['src/._a'] } as never);
    abort.mockResolvedValue({} as never);
  });

  it('announces the size, sends the slices in order and resolves to the files left out', async () => {
    const shares: number[] = [];
    const ignored = await (await beginUpload(target, file()))((s) => shares.push(s));
    expect(begin).toHaveBeenCalledWith({ target, sizeBytes: 5n });
    expect(append.mock.calls.map(([r]) => r.offset)).toEqual([0n, 2n, 4n]);
    expect(shares).toEqual([0.4, 0.8, 1]);
    expect(ignored).toEqual(['src/._a']);
    expect(abort).not.toHaveBeenCalled();
  });

  it('says why the backend does not take the file, with nothing sent', async () => {
    begin.mockRejectedValueOnce(new Error('the name is taken'));
    await expect(beginUpload(target, file())).rejects.toThrow('the name is taken');
    expect(append).not.toHaveBeenCalled();
  });

  it('drops the session when a slice fails, and leaves the refused commit to the backend', async () => {
    append.mockRejectedValueOnce(new Error('disk full'));
    await expect((await beginUpload(target, file()))(vi.fn())).rejects.toThrow('disk full');
    expect(abort).toHaveBeenCalledWith({ uploadId: 'u1' });
    abort.mockClear();
    commit.mockRejectedValueOnce(new Error('corrupted'));
    await expect((await beginUpload(target, file()))(vi.fn())).rejects.toThrow('corrupted');
    expect(abort).not.toHaveBeenCalled();
  });

  it('stops between two slices when it is cancelled', async () => {
    const stop = new AbortController();
    append.mockImplementationOnce(() => {
      stop.abort();
      return Promise.resolve({} as never);
    });
    await expect((await beginUpload(target, file()))(vi.fn(), stop.signal)).rejects.toThrow('Cancelled');
    expect(append).toHaveBeenCalledTimes(1);
    expect(abort).toHaveBeenCalledWith({ uploadId: 'u1' });
    expect(commit).not.toHaveBeenCalled();
  });
});
