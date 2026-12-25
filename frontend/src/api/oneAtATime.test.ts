import { describe, expect, it, vi } from 'vitest';
import { oneAtATime } from './oneAtATime';

describe('oneAtATime', () => {
  it('runs one call at a time, those asked for meanwhile as one when it ends', async () => {
    const answers: ((v: string) => void)[] = [];
    const run = vi.fn(() => new Promise<string>((r) => answers.push(r)));
    const read = oneAtATime(run);
    const first = read();
    const waiting = [read(), read()];
    expect(run).toHaveBeenCalledTimes(1);
    answers[0]?.('first');
    expect(await first).toBe('first');
    await vi.waitFor(() => {
      expect(run).toHaveBeenCalledTimes(2);
    });
    // Asked for while the second runs: a third, not the second's answer.
    const last = read();
    answers[1]?.('second');
    expect(await Promise.all(waiting)).toEqual(['second', 'second']);
    await vi.waitFor(() => {
      expect(run).toHaveBeenCalledTimes(3);
    });
    answers[2]?.('third');
    expect(await last).toBe('third');
  });

  it('goes on after a call that failed, which only its own caller hears', async () => {
    const run = vi
      .fn<() => Promise<string>>()
      .mockRejectedValueOnce(new Error('down'))
      .mockResolvedValue('up');
    const read = oneAtATime(run);
    const first = read();
    const second = read();
    await expect(first).rejects.toThrow('down');
    expect(await second).toBe('up');
    expect(await read()).toBe('up');
    expect(run).toHaveBeenCalledTimes(3);
  });
});
