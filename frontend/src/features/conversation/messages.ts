/**
 * The bodies of an actor's model calls, read as a conversation. The model proxy records them as they
 * travel, in the OpenAI format its paths speak: chat completions and completions, whole or streamed.
 * Any other body gives undefined, and is shown as its raw text.
 */

/** A tool the assistant asks for. */
export interface ToolCall {
  id: string;
  name: string;
  /** The arguments as the model wrote them, normally JSON. */
  args: string;
}

/** One message of a conversation. */
export interface Turn {
  /** Who speaks: "system", "user", "assistant", "tool", or what else the actor sent. */
  role: string;
  text: string;
  /** What the message holds besides text, such as an image, as it was sent. */
  attached?: string;
  /** What the model reasoned before it answered, when the provider tells it. */
  thinking?: string;
  calls?: ToolCall[];
  /** For a tool's result: the id of the call it answers. */
  answers?: string;
}

/** What the actor sent. */
export interface Request {
  model?: string;
  turns: Turn[];
}

/** What the provider answered. */
export interface Reply {
  model?: string;
  turns: Turn[];
  /** The tokens read and written, when the provider counted them. */
  tokens?: { input: number; output: number };
  /** The provider's error message, in place of an answer. */
  error?: string;
  /** Why the model stopped before its answer was whole, such as "length". */
  stopped?: string;
  /** A stream that ended before its last event. */
  cut?: boolean;
}

type Json = Record<string, unknown>;

/** The value as an object; an empty one for anything else. */
function obj(v: unknown): Json {
  return typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Json) : {};
}

/** The value as a list; an empty one for anything else. */
function list(v: unknown): unknown[] {
  return Array.isArray(v) ? v : [];
}

/** The value as text; empty for anything else. */
function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

/** The object a JSON text holds; undefined when it holds none. */
function parse(text: string): Json | undefined {
  try {
    const v: unknown = JSON.parse(text);
    return typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Json) : undefined;
  } catch {
    return undefined;
  }
}

/** The text of a part of a message's content; undefined for an image or another thing. */
function partText(p: unknown): string | undefined {
  const text = typeof p === 'string' ? p : (obj(p).text ?? obj(p).refusal);
  return typeof text === 'string' ? text : undefined;
}

/** A message's content: a text, or parts of which each that is no text is named by its type. */
function contentText(content: unknown): string {
  if (typeof content === 'string') return content;
  return list(content)
    .map((p) => partText(p) ?? `[${str(obj(p).type)}]`)
    .join('\n');
}

/** A message of the wire as a turn. */
function turnOf(m: Json, role = str(m.role)): Turn {
  const thinking = str(m.reasoning_content) || str(m.reasoning);
  const calls = list(m.tool_calls).map((c) => {
    const f = obj(obj(c).function);
    return { id: str(obj(c).id), name: str(f.name), args: str(f.arguments) };
  });
  const attached = list(m.content).filter((p) => partText(p) === undefined);
  return {
    role,
    text: contentText(m.content) || str(m.refusal),
    ...(attached.length > 0 && { attached: JSON.stringify(attached) }),
    ...(thinking && { thinking }),
    ...(calls.length > 0 && { calls }),
    ...(str(m.tool_call_id) && { answers: str(m.tool_call_id) }),
  };
}

/** Reads the body of a request; undefined when it is no conversation. */
export function readRequest(text: string): Request | undefined {
  const body = parse(text);
  if (!body) return undefined;
  const model = str(body.model) && { model: str(body.model) };
  if ('prompt' in body) return { ...model, turns: [{ role: 'user', text: contentText(body.prompt) }] };
  const messages = list(body.messages).map(obj);
  if (messages.length === 0 || messages.some((m) => !str(m.role))) return undefined;
  return { ...model, turns: messages.map((m) => turnOf(m)) };
}

/** The model and the tokens an answer, or an event of it, tells. */
function factsOf(body: Json): Pick<Reply, 'model' | 'tokens'> {
  const usage = obj(body.usage);
  const { prompt_tokens: input, completion_tokens: output } = usage;
  return {
    ...(str(body.model) && { model: str(body.model) }),
    ...(typeof input === 'number' && { tokens: { input, output: Number(output ?? 0) } }),
  };
}

/** The ends of an answer that is whole. */
const WHOLE = new Set(['', 'stop', 'tool_calls', 'function_call']);

/** Why a choice of an answer stopped before it was whole, if it says so. */
function stoppedOf(choices: readonly Json[]): Pick<Reply, 'stopped'> {
  const stopped = choices.map((c) => str(c.finish_reason)).find((r) => !WHOLE.has(r));
  return stopped === undefined ? {} : { stopped };
}

/** The message of the provider's error, if the body holds one. */
function errorOf(body: Json): string {
  return str(body.error) || str(obj(body.error).message);
}

/** Reads the body of an answer; undefined when it is neither a conversation's nor an error. */
export function readReply(text: string, contentType: string): Reply | undefined {
  if (contentType.startsWith('text/event-stream')) return readStream(text);
  const body = parse(text);
  if (!body) return undefined;
  const error = errorOf(body);
  if (error) return { turns: [], error };
  if (!Array.isArray(body.choices)) return undefined;
  const choices = body.choices.map(obj);
  const turns = choices.map((c) =>
    'text' in c ? { role: 'assistant', text: str(c.text) } : turnOf(obj(c.message), 'assistant'),
  );
  return { ...factsOf(body), turns, ...stoppedOf(choices) };
}

/**
 * Puts a streamed answer together from its events; one that does not end with [DONE] was cut.
 * Undefined when what came is neither a conversation's nor an error.
 */
function readStream(text: string): Reply | undefined {
  const turns = new Map<number, Turn>();
  let facts: Pick<Reply, 'model' | 'tokens' | 'stopped'> = {};
  let error = '';
  let done = false;
  let chat = false;
  for (const line of text.split('\n')) {
    if (!line.startsWith('data:')) continue;
    const data = line.slice('data:'.length).trim();
    if (data === '[DONE]') done = true;
    const event = parse(data);
    if (!event) continue;
    chat ||= Array.isArray(event.choices);
    const choices = list(event.choices).map(obj);
    facts = { ...facts, ...factsOf(event), ...stoppedOf(choices) };
    error ||= errorOf(event);
    for (const c of choices) {
      const at = Number(c.index ?? 0);
      const turn = turns.get(at) ?? { role: 'assistant', text: '' };
      turns.set(at, turn);
      addDelta(turn, 'text' in c ? { content: c.text } : obj(c.delta));
    }
  }
  if (text && !chat && !error) return undefined;
  return { ...facts, turns: [...turns.values()], ...(error && { error }), ...(!done && { cut: true }) };
}

/** Adds one event's piece of a message to the turn it belongs to. */
function addDelta(turn: Turn, delta: Json): void {
  turn.text += str(delta.content) + str(delta.refusal);
  const thinking = str(delta.reasoning_content) || str(delta.reasoning);
  if (thinking) turn.thinking = (turn.thinking ?? '') + thinking;
  for (const c of list(delta.tool_calls).map(obj)) {
    const calls = (turn.calls ??= []);
    const at = Number(c.index ?? calls.length);
    const call = (calls[at] ??= { id: '', name: '', args: '' });
    const f = obj(c.function);
    call.id ||= str(c.id);
    call.name += str(f.name);
    call.args += str(f.arguments);
  }
}

/** The turns of a request that the one before did not hold. */
export interface NewTurns {
  turns: Turn[];
  /** Whether the request holds all that was said before it. */
  follows: boolean;
}

/** What a turn says, without the reasoning, which an actor seldom sends back. */
function saying(t: Turn | undefined): string {
  const calls = t?.calls?.map((c) => [c.name, c.args]);
  return JSON.stringify([t?.role, t?.text.trim(), t?.attached, t?.answers, calls]);
}

/** Whether two turns say the same. */
function same(a: Turn | undefined, b: Turn | undefined): boolean {
  return saying(a) === saying(b);
}

/** Whether a turn gives the model its instructions, which are no part of what was said. */
function instructs(t: Turn): boolean {
  return t.role === 'system' || t.role === 'developer';
}

/**
 * What a request adds to the chat before it: an actor sends the whole conversation every time. The
 * answer it got, which it sends as part of the history, is left out while it is as it was given.
 * A request that does not hold all that was said before gives everything it says, since that is all
 * the model received. Instructions show when they are new, and do not tell one conversation from
 * another: an actor may write the time in them.
 */
export function newTurns(
  before: { turns: readonly Turn[]; reply: readonly Turn[] } | undefined,
  turns: readonly Turn[],
): NewTurns {
  const sent = before?.turns.filter((t) => !instructs(t)) ?? [];
  const said = turns.filter((t) => !instructs(t));
  let known = 0;
  while (known < sent.length && same(sent[known], said[known])) known += 1;
  const follows = known === sent.length;
  if (!follows) known = 0;
  else for (const r of before?.reply ?? []) if (same(r, said[known])) known += 1;
  // Each instruction given before stands for one of these: one that is repeated is new
  const given = before?.turns.filter(instructs) ?? [];
  let seen = 0;
  const added = turns.filter((t) => {
    if (!instructs(t)) return seen++ >= known;
    const at = given.findIndex((g) => same(g, t));
    if (at !== -1) given.splice(at, 1);
    return at === -1;
  });
  return { turns: added, follows };
}
