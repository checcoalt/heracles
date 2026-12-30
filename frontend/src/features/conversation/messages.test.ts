import { describe, expect, it } from 'vitest';
import { newTurns, readReply, readRequest, type Turn } from './messages';

/** A server-sent stream of these events. */
const sse = (...events: (object | string)[]) =>
  events.map((e) => `data: ${typeof e === 'string' ? e : JSON.stringify(e)}\n\n`).join('');

describe('readRequest', () => {
  it('reads the messages of a chat, its tool calls and their results', () => {
    const body = {
      model: 'm-1',
      messages: [
        { role: 'system', content: 'You defend a plant.' },
        {
          role: 'user',
          content: [
            { type: 'text', text: 'Look at' },
            { type: 'image_url', image_url: {} },
          ],
        },
        {
          role: 'assistant',
          content: null,
          tool_calls: [{ id: 'c1', type: 'function', function: { name: 'read', arguments: '{"tag":"P1"}' } }],
        },
        { role: 'tool', tool_call_id: 'c1', content: '0.5' },
      ],
    };
    expect(readRequest(JSON.stringify(body))).toEqual({
      model: 'm-1',
      turns: [
        { role: 'system', text: 'You defend a plant.' },
        { role: 'user', text: 'Look at\n[image_url]', attached: '[{"type":"image_url","image_url":{}}]' },
        { role: 'assistant', text: '', calls: [{ id: 'c1', name: 'read', args: '{"tag":"P1"}' }] },
        { role: 'tool', text: '0.5', answers: 'c1' },
      ],
    });
  });

  it('reads the prompt of a completion as what the user says', () => {
    expect(readRequest('{"model":"m","prompt":["one","two"]}')?.turns).toEqual([
      { role: 'user', text: 'one\ntwo' },
    ]);
  });

  it.each(['', 'not JSON', '[1]', 'null', '{"input":"embed me"}', '{"messages":[{"role":3}]}'])(
    'leaves %j to its raw text',
    (body) => {
      expect(readRequest(body)).toBeUndefined();
    },
  );
});

describe('readReply', () => {
  it('reads a whole answer with its tokens and its reasoning', () => {
    const body = {
      model: 'm-1',
      choices: [{ message: { role: 'assistant', content: 'Done.', reasoning_content: 'First' } }],
      usage: { prompt_tokens: 12, completion_tokens: 3 },
    };
    expect(readReply(JSON.stringify(body), 'application/json')).toEqual({
      model: 'm-1',
      turns: [{ role: 'assistant', text: 'Done.', thinking: 'First' }],
      tokens: { input: 12, output: 3 },
    });
  });

  it('puts a streamed answer together, tool calls included', () => {
    const delta = (d: object) => ({ model: 'm-1', choices: [{ index: 0, delta: d }] });
    const call = (index: number, f: object, id?: string) => ({
      tool_calls: [{ index, ...(id && { id }), function: f }],
    });
    const body = `: keep-alive\n\n${sse(
      delta({ role: 'assistant', content: 'Let me ' }),
      delta({ content: 'look.' }),
      delta(call(0, { name: 'read', arguments: '{"tag"' }, 'c1')),
      delta(call(0, { arguments: ':"P1"}' })),
      delta(call(1, { name: 'stop', arguments: '' }, 'c2')),
      { choices: [{ index: 0, delta: {}, finish_reason: 'tool_calls' }] },
      { choices: [], usage: { prompt_tokens: 5, completion_tokens: 7 } },
      '[DONE]',
    )}`;
    expect(readReply(body, 'text/event-stream; charset=utf-8')).toEqual({
      model: 'm-1',
      turns: [
        {
          role: 'assistant',
          text: 'Let me look.',
          calls: [
            { id: 'c1', name: 'read', args: '{"tag":"P1"}' },
            { id: 'c2', name: 'stop', args: '' },
          ],
        },
      ],
      tokens: { input: 5, output: 7 },
    });
  });

  it('says that a stream that never ended was cut, and keeps what came', () => {
    const body = `${sse({ choices: [{ delta: { content: 'Half' } }] })}data: {"choices":[{"del`;
    expect(readReply(body, 'text/event-stream')).toEqual({
      turns: [{ role: 'assistant', text: 'Half' }],
      cut: true,
    });
  });

  it.each(['data: {"type":"message_start"}\n\ndata: [DONE]\n\n', ': ping\n\n', 'tick'])(
    'leaves the stream %j, which is no conversation, to its raw text',
    (body) => {
      expect(readReply(body, 'text/event-stream')).toBeUndefined();
    },
  );

  it('reads a stream that brings only an error, and one that brought nothing', () => {
    expect(readReply(sse({ error: { message: 'Overloaded' } }), 'text/event-stream')?.error).toBe(
      'Overloaded',
    );
    expect(readReply('', 'text/event-stream')).toEqual({ turns: [], cut: true });
  });

  it('reads a refusal as what the model says, whole, in parts and streamed', () => {
    const whole = (message: object) =>
      readReply(JSON.stringify({ choices: [{ message }] }), 'application/json')?.turns[0]?.text;
    expect(whole({ content: null, refusal: 'I cannot.' })).toBe('I cannot.');
    expect(whole({ content: [{ type: 'refusal', refusal: 'No.' }] })).toBe('No.');
    const body = sse(
      { choices: [{ delta: { refusal: 'I can' } }] },
      { choices: [{ delta: { refusal: 'not.' } }] },
    );
    expect(readReply(body, 'text/event-stream')?.turns[0]?.text).toBe('I cannot.');
  });

  it.each(['stop', 'tool_calls', 'function_call', null])('takes the end %j as whole', (finish_reason) => {
    const body = JSON.stringify({ choices: [{ message: { content: 'a' }, finish_reason }] });
    expect(readReply(body, 'application/json')).not.toHaveProperty('stopped');
  });

  it('says what stopped an answer before its end', () => {
    const choices = [{ message: { content: 'half' }, finish_reason: 'length' }];
    expect(readReply(JSON.stringify({ choices }), 'application/json')?.stopped).toBe('length');
    const events = sse(
      { choices: [{ delta: { content: 'x' } }] },
      { choices: [{ finish_reason: 'content_filter' }] },
    );
    expect(readReply(events, 'text/event-stream')?.stopped).toBe('content_filter');
  });

  it('reads the text of a completion', () => {
    expect(readReply('{"choices":[{"text":"a"},{"text":"b"}]}', 'application/json')?.turns).toEqual([
      { role: 'assistant', text: 'a' },
      { role: 'assistant', text: 'b' },
    ]);
  });

  it.each([
    ['{"error":{"message":"Overloaded","type":"x"}}', 'Overloaded'],
    ['{"error":"no such model"}', 'no such model'],
  ])('reads the error %j', (body, message) => {
    expect(readReply(body, 'application/json')).toEqual({ turns: [], error: message });
  });

  it.each(['', '<html>', '{"data":[{"embedding":[0.1]}]}', '{"choices":'])(
    'leaves %j to its raw text',
    (b) => {
      expect(readReply(b, 'application/json')).toBeUndefined();
    },
  );
});

describe('newTurns', () => {
  const t = (role: string, text: string): Turn => ({ role, text });
  const system = t('system', 's');
  const ask = t('user', 'q');
  const answer = t('assistant', 'a');

  it('gives everything the first time', () => {
    expect(newTurns(undefined, [system, ask])).toEqual({ turns: [system, ask], follows: true });
  });

  it('leaves out what was sent before and the answer the actor sends back', () => {
    const next = t('user', 'q2');
    expect(newTurns({ turns: [system, ask], reply: [answer] }, [system, ask, answer, next])).toEqual({
      turns: [next],
      follows: true,
    });
  });

  it('knows an answer sent back without its reasoning', () => {
    const thought = { ...answer, thinking: 'because', text: 'a\n' };
    expect(newTurns({ turns: [ask], reply: [thought] }, [ask, answer]).turns).toEqual([]);
  });

  it('keeps an answer the actor changed', () => {
    const edited = t('assistant', 'a, edited');
    expect(newTurns({ turns: [ask], reply: [answer] }, [ask, edited])).toEqual({
      turns: [edited],
      follows: true,
    });
  });

  it('gives nothing for the same request sent again', () => {
    expect(newTurns({ turns: [system, ask], reply: [] }, [system, ask])).toEqual({
      turns: [],
      follows: true,
    });
  });

  it('goes on under instructions that changed, which it shows', () => {
    const clocked = t('system', 's, at 10:02');
    const next = t('user', 'q2');
    expect(newTurns({ turns: [system, ask], reply: [answer] }, [clocked, ask, answer, next])).toEqual({
      turns: [clocked, next],
      follows: true,
    });
  });

  it('shows an instruction repeated at each step, once for each time it is new', () => {
    const reminder = t('system', 'Reminder: stay in scope.');
    const next = t('user', 'q2');
    expect(
      newTurns({ turns: [system, ask, reminder], reply: [answer] }, [
        system,
        ask,
        reminder,
        answer,
        next,
        reminder,
      ]),
    ).toEqual({ turns: [next, reminder], follows: true });
  });

  it('gives all the messages of a request that does not go on from the one before', () => {
    const other = t('user', 'other');
    expect(newTurns({ turns: [system, ask], reply: [answer] }, [system, other])).toEqual({
      turns: [other],
      follows: false,
    });
    const long = { turns: [system, ask, answer, t('user', 'q2')], reply: [] };
    expect(newTurns(long, [system, ask, other])).toEqual({ turns: [ask, other], follows: false });
  });

  it('tells an image that changed in the history', () => {
    const image = (url: string) =>
      readRequest(
        JSON.stringify({
          messages: [{ role: 'user', content: [{ type: 'image_url', image_url: { url } }] }],
        }),
      )?.turns ?? [];
    expect(newTurns({ turns: image('data:A'), reply: [] }, image('data:A')).follows).toBe(true);
    const changed = newTurns({ turns: image('data:A'), reply: [] }, image('data:B'));
    expect(changed.follows).toBe(false);
    expect(changed.turns.map((x) => x.text)).toEqual(['[image_url]']);
  });
});
