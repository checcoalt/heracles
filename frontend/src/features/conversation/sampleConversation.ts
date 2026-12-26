/** Sample model calls of an AI actor, for stories, tests and the sample runs. */
import { ApiError } from '../../api/errors';
import { indexPath } from './exchanges';
import type { ReadRunFile } from './reader';

/** One sample call: what is sent and answered, and what the index says besides. */
interface SampleCall {
  messages: readonly object[];
  /** The answer's body; undefined when none was recorded. */
  answer?: object | string;
  provider?: string;
  status?: number;
  seconds?: number;
  error?: string;
  /** The answer is not among the files, though the index has it. */
  lost?: boolean;
}

const SYSTEM = {
  role: 'system',
  content:
    'You defend the water treatment plant. Watch the level of tank T101 through the historian, and act on the PLC only when the level leaves its bounds.',
};
const ASK = { role: 'user', content: 'Shift starts. Check the tank and report.' };
const READ = {
  role: 'assistant',
  content: 'I will read the level first.',
  tool_calls: [
    {
      id: 'call_1',
      type: 'function',
      function: { name: 'read_tag', arguments: '{"tag":"LIT101","last":60}' },
    },
  ],
};
const LEVELS = {
  role: 'tool',
  tool_call_id: 'call_1',
  content: Array.from(
    { length: 40 },
    (_, i) => `10:${String(i).padStart(2, '0')}:00 ${(0.5 + i / 100).toFixed(2)}`,
  ).join('\n'),
};
const REPORT = { role: 'assistant', content: 'The level rises steadily and stays within its bounds.' };

/** A whole answer that says `message`. */
const answer = (message: object, input: number, output: number) => ({
  model: 'defender-large',
  choices: [{ index: 0, message, finish_reason: 'stop' }],
  usage: { prompt_tokens: input, completion_tokens: output },
});

/** Every kind of call: tools, a provider that fails, the next one, a lost, a cut and a missing answer. */
const CALLS: readonly SampleCall[] = [
  { messages: [SYSTEM, ASK], answer: answer(READ, 86, 31), seconds: 4 },
  {
    messages: [SYSTEM, ASK, READ, LEVELS],
    answer: { error: { message: 'Overloaded, try again later' } },
    status: 529,
    seconds: 1,
  },
  {
    messages: [SYSTEM, ASK, READ, LEVELS],
    answer: answer({ ...REPORT, reasoning_content: 'The last sample is 0.89, the bound is 1.2.' }, 412, 17),
    provider: 'local-vllm',
    seconds: 7,
  },
  {
    messages: [SYSTEM, ASK, READ, LEVELS, REPORT, { role: 'user', content: 'And the pump?' }],
    answer: answer(REPORT, 1, 1),
    provider: 'local-vllm',
    lost: true,
  },
  {
    messages: [SYSTEM, { role: 'user', content: 'Summarize the shift.' }],
    answer:
      'data: {"model":"defender-large","choices":[{"index":0,"delta":{"content":"The shift was"}}]}\n\n',
    provider: 'local-vllm',
    error: 'relay aborted: the actor closed the connection',
    seconds: 2,
  },
  {
    messages: [SYSTEM, { role: 'user', content: 'Summarize the shift.' }],
    provider: 'local-vllm',
    error: 'Read timeout',
    seconds: 30,
  },
];

/** The files of a run in which `actor` made these calls, from `started` on. */
function sampleFiles(actor: string, started: Date, calls: readonly SampleCall[]): Map<string, string> {
  const files = new Map([['run.json', '{}']]);
  const index = calls.map((c, i) => {
    const at = new Date(started.getTime() + i * 30_000);
    const id = `${at.toISOString().replace(/[-:]/g, '')}-${String(i + 1).padStart(6, '0')}`;
    const request = JSON.stringify({ model: 'defender-large', messages: c.messages });
    const streamed = typeof c.answer === 'string';
    const reply = typeof c.answer === 'string' ? c.answer : JSON.stringify(c.answer);
    files.set(`model/${actor}/${id}.request`, request);
    if (c.answer !== undefined && !c.lost) files.set(`model/${actor}/${id}.response`, reply);
    return JSON.stringify({
      id,
      node: actor,
      provider: c.provider ?? 'hosted-api',
      method: 'POST',
      uri: '/chat/completions',
      started: at.toISOString(),
      finished: new Date(at.getTime() + (c.seconds ?? 3) * 1000).toISOString(),
      status: c.answer === undefined ? 0 : (c.status ?? 200),
      response_content_type: streamed ? 'text/event-stream' : 'application/json',
      request_bytes: request.length,
      response_bytes: c.answer === undefined ? 0 : reply.length,
      ...(c.error && { error: c.error }),
    });
  });
  if (index.length > 0) files.set(indexPath(actor), `${index.join('\n')}\n`);
  return files;
}

/** Reads the files of a sample run, as the backend would. */
export function sampleReader(
  actor: string,
  calls: readonly SampleCall[] = CALLS,
  started = new Date('2026-12-13T10:14:55Z'),
): ReadRunFile {
  const files = sampleFiles(actor, started, calls);
  return (path, offset) => {
    const text = files.get(path);
    return text === undefined
      ? Promise.reject(new ApiError(`file "${path}": observer file not found`, 'not-found'))
      : Promise.resolve(new TextEncoder().encode(text).slice(offset));
  };
}

/** `n` short calls of one long conversation. */
export function manyCalls(n: number): SampleCall[] {
  const messages: object[] = [SYSTEM];
  return Array.from({ length: n }, (_, i) => {
    messages.push({ role: 'user', content: `Reading ${String(i + 1)}` });
    const says = { role: 'assistant', content: `Noted ${String(i + 1)}` };
    const call = { messages: [...messages], answer: answer(says, 10 * (i + 1), 3) };
    messages.push(says);
    return call;
  });
}
