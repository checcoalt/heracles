import { describe, expect, it } from 'vitest';
import { ApiError } from '../../api/errors';
import { ConversationReader, PAGE } from './reader';

/** A run's files a test writes, with every read of them. */
class FakeRun {
  readonly files = new Map([['run.json', '{}']]);
  readonly reads: [string, number][] = [];
  readonly read = (path: string, offset: number): Promise<Uint8Array> => {
    this.reads.push([path, offset]);
    const text = this.files.get(path);
    return text === undefined
      ? Promise.reject(new ApiError('file not found', 'not-found'))
      : Promise.resolve(new TextEncoder().encode(text).slice(offset));
  };

  append(path: string, text: string) {
    this.files.set(path, (this.files.get(path) ?? '') + text);
  }

  /** Records call `i` of the red actor, which says `says` after what it said before. */
  call(i: number, says: string[], answer: string | undefined, extra: object = {}) {
    const id = `c${String(i)}`;
    const request = JSON.stringify({ model: 'm', messages: says.map((s) => ({ role: 'user', content: s })) });
    this.files.set(`model/red/${id}.request`, request);
    const reply = JSON.stringify({ choices: [{ message: { content: answer } }] });
    if (answer !== undefined) this.files.set(`model/red/${id}.response`, reply);
    const line = {
      id,
      uri: '/chat/completions',
      started: '2026-12-25T10:00:00Z',
      status: answer === undefined ? 0 : 200,
      request_bytes: request.length,
      response_bytes: answer === undefined ? 0 : reply.length,
      response_content_type: 'application/json',
      ...extra,
    };
    this.append(INDEX, `${JSON.stringify(line)}\n`);
  }
}
const INDEX = 'model/red/exchanges.jsonl';

const texts = (turns: readonly { text: string }[] | undefined) => turns?.map((t) => t.text);

describe('ConversationReader', () => {
  it('is empty while the actor has made no call', async () => {
    const run = new FakeRun();
    expect(await new ConversationReader(run.read, 'red').update()).toEqual({
      exchanges: [],
      earlier: 0,
      unreadable: 0,
    });
  });

  it('reads only what is new at each round', async () => {
    const run = new FakeRun();
    const reader = new ConversationReader(run.read, 'red');
    run.call(1, ['a'], 'one');
    const first = await reader.update();
    expect(first.exchanges.map((e) => [e.call.id, texts(e.request.content?.turns)])).toEqual([['c1', ['a']]]);
    const size = run.files.get(INDEX)?.length ?? 0;

    run.reads.length = 0;
    expect((await reader.update()).exchanges).toHaveLength(1);
    expect(run.reads).toEqual([[INDEX, size]]);

    run.reads.length = 0;
    run.call(2, ['a', 'b'], 'two');
    const next = await reader.update();
    expect(texts(next.exchanges[1]?.request.content?.turns)).toEqual(['b']);
    expect(texts(next.exchanges[1]?.reply.content?.turns)).toEqual(['two']);
    expect(run.reads.map(([path]) => path)).toEqual([INDEX, 'model/red/c2.request', 'model/red/c2.response']);
  });

  it('waits for the end of a line still being written, and counts one it cannot read', async () => {
    const run = new FakeRun();
    const reader = new ConversationReader(run.read, 'red');
    run.append(INDEX, 'not JSON\n{"id":"c\u00e9');
    expect(await reader.update()).toEqual({ exchanges: [], earlier: 0, unreadable: 1 });
    run.append(INDEX, '1","started":"2026-12-25T10:00:00Z","status":0}\n');
    const done = await reader.update();
    expect(done.exchanges.map((e) => e.call.id)).toEqual(['c\u00e91']);
    expect(done.unreadable).toBe(1);
  });

  it('starts from the last calls and gives the earlier ones when asked', async () => {
    const run = new FakeRun();
    const said: string[] = [];
    for (let i = 1; i <= PAGE + 3; i++) {
      said.push(`q${String(i)}`);
      run.call(i, said, `a${String(i)}`);
    }
    const reader = new ConversationReader(run.read, 'red');
    const last = await reader.update();
    expect([last.exchanges.length, last.earlier]).toEqual([PAGE, 3]);
    // The first of them says only what the call before it had not.
    expect(texts(last.exchanges[0]?.request.content?.turns)).toEqual(['q4']);
    const all = await reader.earlier();
    expect([all.exchanges.length, all.earlier]).toEqual([PAGE + 3, 0]);
    expect(all.exchanges.map((e) => texts(e.request.content?.turns))).toEqual(said.map((s) => [s]));
  });

  it('says that a body is missing, cut, or never came', async () => {
    const run = new FakeRun();
    run.call(1, ['a'], 'lost');
    run.files.delete('model/red/c1.response');
    run.call(2, ['a', 'b'], undefined, { error: 'connection refused' });
    run.call(3, ['a', 'b', 'c'], 'half');
    run.files.set('model/red/c3.response', '{"choi');
    run.call(4, ['d'], 'kept', { error: 'unexpected EOF' });
    const { exchanges } = await new ConversationReader(run.read, 'red').update();
    expect(exchanges.map((e) => e.reply.note)).toEqual([
      'The recorded answer is missing from the run.',
      'No answer came: connection refused',
      'Only 6 B of the 44 B of the recorded answer are in the run.',
      'The answer was cut short: unexpected EOF',
    ]);
    expect(exchanges[2]?.reply.raw).toBe('{"choi');
  });

  it('goes on across calls that are no chat, also where a page begins', async () => {
    const run = new FakeRun();
    const other = (i: number) => {
      run.call(i, [], 'x', { uri: '/embeddings' });
      run.files.set(`model/red/c${String(i)}.request`, '{"input":"embed me"}');
    };
    run.call(1, ['a'], 'one');
    other(2);
    run.call(3, ['a', 'b'], 'two');
    const near = await new ConversationReader(run.read, 'red').update();
    expect(near.exchanges[2]?.request.content).toMatchObject({ turns: [{ text: 'b' }], follows: true });
    for (let i = 4; i < 4 + PAGE; i++) other(i);
    run.call(4 + PAGE, ['a', 'b', 'c'], 'three');
    run.reads.length = 0;
    const far = await new ConversationReader(run.read, 'red').update();
    // The calls before the page that are no chat are not even read
    expect(run.reads.filter(([path]) => path === 'model/red/c4.request')).toEqual([]);
    expect(far.exchanges.at(-1)?.request.content).toMatchObject({ turns: [{ text: 'c' }], follows: true });
  });

  it('gives the very same conversation when nothing was added', async () => {
    const run = new FakeRun();
    const reader = new ConversationReader(run.read, 'red');
    run.call(1, ['a'], 'one');
    const first = await reader.update();
    expect(await reader.update()).toBe(first);
    run.call(2, ['a', 'b'], 'two');
    expect(await reader.update()).not.toBe(first);
  });

  it('reads one at a time, so no call comes twice', async () => {
    const run = new FakeRun();
    run.call(1, ['a'], 'one');
    const reader = new ConversationReader(run.read, 'red');
    const [, second] = await Promise.all([reader.update(), reader.update()]);
    expect(second.exchanges).toHaveLength(1);
  });

  it('tells a run that was deleted from an actor that made no call', async () => {
    const run = new FakeRun();
    const reader = new ConversationReader(run.read, 'red');
    expect((await reader.update()).exchanges).toEqual([]);
    run.files.clear();
    await expect(reader.update()).rejects.toThrow('not found');
  });

  it('gives a body it does not understand as its text', async () => {
    const run = new FakeRun();
    run.call(1, [], 'x');
    run.files.set('model/red/c1.request', '{"input":"embed me"}');
    run.files.set('model/red/c1.response', 'plain');
    const { exchanges } = await new ConversationReader(run.read, 'red').update();
    expect([exchanges[0]?.request.raw, exchanges[0]?.reply.raw]).toEqual(['{"input":"embed me"}', 'plain']);
  });

  it('takes up again where a read failed', async () => {
    const run = new FakeRun();
    run.call(1, ['a'], 'one');
    run.call(2, ['a', 'b'], 'two');
    let away = true;
    const reader = new ConversationReader((path, offset) => {
      if (away && path.includes('c2')) return Promise.reject(new ApiError('away', 'unreachable'));
      return run.read(path, offset);
    }, 'red');
    await expect(reader.update()).rejects.toThrow('away');
    away = false;
    const { exchanges } = await reader.update();
    expect(exchanges.map((e) => texts(e.request.content?.turns))).toEqual([['a'], ['b']]);
  });
});
