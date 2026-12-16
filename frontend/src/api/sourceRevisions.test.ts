import { describe, expect, it } from 'vitest';
import { SourceRevisions } from './sourceRevisions';

describe('SourceRevisions', () => {
  it('writes at the revision read, and later writes at the one it produced', async () => {
    const revs = new SourceRevisions();
    const sent: string[] = [];
    await revs.write('r1', (expected) => {
      sent.push(expected);
      return Promise.resolve('r2');
    });
    // The canvas read r1 too: its write goes out at r2, which this tab produced.
    await revs.write('r1', (expected) => {
      sent.push(expected);
      return Promise.resolve('r3');
    });
    expect(sent).toEqual(['r1', 'r2']);
    expect(revs.latest('r1')).toBe('r3');
    // A revision read elsewhere is not one this tab knows: it stays as read.
    expect(revs.latest('r9')).toBe('r9');
  });

  it('runs writes one at a time, the second after the first settles', async () => {
    const revs = new SourceRevisions();
    let release: (rev: string) => void = () => undefined;
    const order: string[] = [];
    const first = revs.write('r1', (expected) => {
      order.push(`first at ${expected}`);
      return new Promise<string>((resolve) => {
        release = resolve;
      });
    });
    const second = revs.write('r1', (expected) => {
      order.push(`second at ${expected}`);
      return Promise.resolve('r3');
    });
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(order).toEqual(['first at r1']);
    release('r2');
    await expect(first).resolves.toBe('r2');
    await expect(second).resolves.toBe('r3');
    expect(order).toEqual(['first at r1', 'second at r2']);
  });

  it('goes on after a failed write, which records nothing', async () => {
    const revs = new SourceRevisions();
    await expect(revs.write('r1', () => Promise.reject(new Error('stale')))).rejects.toThrow('stale');
    await expect(revs.write('r1', (expected) => Promise.resolve(`${expected}+`))).resolves.toBe('r1+');
  });

  it('takes a write that brings back an older revision as the newest, with no loop', async () => {
    const revs = new SourceRevisions();
    await revs.write('r1', () => Promise.resolve('r2'));
    await revs.write('r2', () => Promise.resolve('r1'));
    expect(revs.latest('r1')).toBe('r1');
    expect(revs.latest('r2')).toBe('r1');
  });

  it('records nothing for a write that changed no revision', async () => {
    const revs = new SourceRevisions();
    await revs.write('r1', () => Promise.resolve('r1'));
    expect(revs.latest('r1')).toBe('r1');
  });
});
