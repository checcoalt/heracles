/**
 * The source revisions of one open scenario, shared by every view of it in this tab (the canvas,
 * the files panel). A revision is scenario-wide: a write from one view makes the revision another
 * view read stale, though that view's content did not change. This records the revisions this
 * tab's own writes produced, so each view writes at the newest one its read leads to; a change
 * made elsewhere is not recorded, and a view that has not read it still fails with a conflict.
 * Writes run one at a time, because two writes at the same revision would refuse each other.
 */
export class SourceRevisions {
  /** Each revision this tab wrote over, to the revision its write produced. */
  private readonly produced = new Map<string, string>();
  /** The last write in line; the next one starts after it settles. */
  private queue: Promise<unknown> = Promise.resolve();

  /** The newest revision this tab's own writes made of `read`, or `read` itself. */
  latest(read: string): string {
    let rev = read;
    for (let next = this.produced.get(rev); next !== undefined; next = this.produced.get(rev)) rev = next;
    return rev;
  }

  /** The newest revision of `read` once the writes already in line have settled. */
  async settled(read: string): Promise<string> {
    await this.queue;
    return this.latest(read);
  }

  /**
   * Runs a write once the writes before it have settled, at the newest revision of `read`, and
   * records the revision it returns. One that `replaced` the sources, as a branch switch does, is not
   * recorded: a view of the old ones conflicts, like one that has not read a change made elsewhere.
   */
  write(
    read: string,
    run: (expected: string) => Promise<string>,
    replaced: () => boolean = () => false,
  ): Promise<string> {
    const done = this.queue.then(async () => {
      const expected = this.latest(read);
      const after = await run(expected);
      if (after !== expected) {
        // A write that brings back an older content brings back its revision: it is the newest again.
        this.produced.delete(after);
        if (!replaced()) this.produced.set(expected, after);
      }
      return after;
    });
    this.queue = done.catch(() => undefined);
    return done;
  }
}
