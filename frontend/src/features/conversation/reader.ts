import { ApiError } from '../../api/errors';
import { formatBytes } from '../../format/bytes';
import { indexPath, parseExchanges, type ModelExchange } from './exchanges';
import { newTurns, readReply, readRequest, type NewTurns, type Reply, type Turn } from './messages';

/** Reads a file of the run from its byte `offset` on; rejects with "not-found" when it has none. */
export type ReadRunFile = (path: string, offset: number) => Promise<Uint8Array>;

/** How many calls a conversation starts from, and adds each time earlier ones are asked for. */
export const PAGE = 20;

/** A recorded body as it reads: its content, or its text when it is no conversation, and what it lacks. */
export interface Body<T> {
  content?: T;
  raw?: string;
  /** Why the body is not whole. */
  note?: string;
}

/** One model call: what the actor said since the call before, and the answer. */
export interface Exchange {
  call: ModelExchange;
  request: Body<NewTurns & { model?: string }>;
  reply: Body<Reply>;
}

/** What is read of an actor's conversation so far. */
export interface Conversation {
  /** In the order the calls ended. */
  exchanges: readonly Exchange[];
  /** The calls before the first of them. */
  earlier: number;
  /** Lines of the index that could not be read. */
  unreadable: number;
}

/** What is new in the index of an actor's calls. */
export interface NewCalls {
  calls: ModelExchange[];
  /** Lines that are no records. */
  unreadable: number;
  /** The byte the next read starts from. */
  end: number;
}

/**
 * Reads the calls an actor's index holds from its byte `from` on, up to its last whole line: what
 * follows is still being written.
 */
export async function readIndex(read: ReadRunFile, actor: string, from: number): Promise<NewCalls> {
  const bytes = await read(indexPath(actor), from);
  const whole = bytes.subarray(0, bytes.lastIndexOf(0x0a) + 1);
  return { ...parseExchanges(new TextDecoder().decode(whole)), end: from + whole.length };
}

/** What a read gives; undefined when the run does not have the file. */
async function ifFound<T>(reading: Promise<T>): Promise<T | undefined> {
  try {
    return await reading;
  } catch (e) {
    if (e instanceof ApiError && e.failure === 'not-found') return undefined;
    throw e;
  }
}

/** What a call said and was answered, which the next is compared with. */
interface Said {
  turns: readonly Turn[];
  reply: readonly Turn[];
}

/**
 * Reads an actor's conversation from the files of its run: the index from where the last read ended,
 * and the bodies of the calls it did not have. A read that fails leaves what was read, and the next
 * goes on from there.
 */
export class ConversationReader {
  private readonly calls: ModelExchange[] = [];
  private readonly exchanges: Exchange[] = [];
  /** The bytes of the index read, up to the end of a line. */
  private indexed = 0;
  private unreadable = 0;
  /** The place in calls of the first exchange; undefined until the index was read. */
  private first: number | undefined;
  /** What the last chat said. */
  private last: Said | undefined;
  /** What the last read gave: given again while nothing is added, so that nothing moves on screen. */
  private given: Conversation = { exchanges: [], earlier: 0, unreadable: 0 };
  /** The read under way: a second one waits for it. */
  private reading: Promise<unknown> = Promise.resolve();

  private readonly read: ReadRunFile;
  private readonly actor: string;

  constructor(read: ReadRunFile, actor: string) {
    this.read = read;
    this.actor = actor;
  }

  /** Reads the calls recorded since the last read. */
  update(): Promise<Conversation> {
    return this.afterReading(async () => {
      await this.readNewCalls();
      if (this.first === undefined) {
        const first = Math.max(0, this.calls.length - PAGE);
        this.last = await this.saidBefore(first);
        this.first = first;
      }
      for (const call of this.calls.slice(this.first + this.exchanges.length)) {
        const { exchange, said } = await this.readCall(call, this.last);
        this.exchanges.push(exchange);
        this.last = said;
      }
    });
  }

  /** Reads the calls before the first one. */
  earlier(): Promise<Conversation> {
    return this.afterReading(async () => {
      const end = this.first ?? 0;
      const start = Math.max(0, end - PAGE);
      let before = await this.saidBefore(start);
      const page: Exchange[] = [];
      for (const call of this.calls.slice(start, end)) {
        const { exchange, said } = await this.readCall(call, before);
        page.push(exchange);
        before = said;
      }
      this.exchanges.unshift(...page);
      this.first = start;
    });
  }

  /** Runs a read once the one under way has ended, and gives what is read by then. */
  private afterReading(run: () => Promise<void>): Promise<Conversation> {
    const mine = this.reading.then(run);
    this.reading = mine.catch(() => undefined);
    return mine.then(() => {
      const { exchanges, unreadable } = this.given;
      if (exchanges.length !== this.exchanges.length || unreadable !== this.unreadable)
        this.given = {
          exchanges: [...this.exchanges],
          earlier: this.first ?? 0,
          unreadable: this.unreadable,
        };
      return this.given;
    });
  }

  /**
   * Reads the calls the index has since the last read. An actor with no call has no index;
   * neither has a run that was deleted, whose record is then missing too and rejects.
   */
  private async readNewCalls(): Promise<void> {
    const added = await ifFound(readIndex(this.read, this.actor, this.indexed));
    if (!added) {
      await this.read('run.json', 0);
      return;
    }
    this.calls.push(...added.calls);
    this.unreadable += added.unreadable;
    this.indexed = added.end;
  }

  /**
   * What the last chat before the call at `at` said; undefined when there is none. A call to another
   * path than the chat's is passed over without a read: there may be hundreds.
   */
  private async saidBefore(at: number): Promise<Said | undefined> {
    for (const call of this.calls.slice(0, at).reverse()) {
      if (!/\/completions(\?|$)/.test(call.uri)) continue;
      const { said } = await this.readCall(call, undefined);
      if (said) return said;
    }
    return undefined;
  }

  /**
   * Reads the bodies of a call, as what it adds to `before`, the last chat; a call that is no chat, such
   * as an embedding, leaves that as it is.
   */
  private async readCall(
    call: ModelExchange,
    before: Said | undefined,
  ): Promise<{ exchange: Exchange; said: Said | undefined }> {
    const path = `model/${this.actor}/${call.id}`;
    const answered = call.status !== 0 || call.responseBytes > 0;
    const [sent, received] = await Promise.all([
      ifFound(this.read(`${path}.request`, 0)),
      answered ? ifFound(this.read(`${path}.response`, 0)) : undefined,
    ]);
    const { content: sentTurns, ...request } = bodyOf('request', sent, call.requestBytes, readRequest);
    const reply: Body<Reply> = answered
      ? bodyOf('answer', received, call.responseBytes, (text) => readReply(text, call.contentType))
      : { note: call.error ? `No answer came: ${call.error}` : 'No answer came.' };
    if (answered && call.error) reply.note ??= `The answer was cut short: ${call.error}`;
    return {
      exchange: {
        call,
        request: {
          ...request,
          ...(sentTurns && { content: { ...sentTurns, ...newTurns(before, sentTurns.turns) } }),
        },
        reply,
      },
      said: sentTurns ? { turns: sentTurns.turns, reply: reply.content?.turns ?? [] } : before,
    };
  }
}

/** A recorded body as `read` understands it, compared with the size the index gives it. */
function bodyOf<T>(
  what: string,
  bytes: Uint8Array | undefined,
  size: number,
  read: (text: string) => T | undefined,
): Body<T> {
  if (!bytes) return { note: `The recorded ${what} is missing from the run.` };
  const text = new TextDecoder().decode(bytes);
  const content = read(text);
  return {
    ...(content !== undefined ? { content } : text && { raw: text }),
    ...(bytes.length < size && {
      note: `Only ${formatBytes(bytes.length)} of the ${formatBytes(size)} of the recorded ${what} are in the run.`,
    }),
  };
}
