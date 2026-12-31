import { describe, expect, it } from 'vitest';
import { callDuration, callStatus, parseExchanges, type ModelExchange } from './exchanges';

describe('model calls', () => {
  it('parses the index and counts lines it cannot read', () => {
    const text = [
      JSON.stringify({
        id: 'a',
        node: 'n',
        provider: 'p',
        method: 'POST',
        uri: '/v1',
        started: '2026-12-13T10:00:00Z',
        finished: '2026-12-13T10:00:08.400Z',
        status: 200,
        request_bytes: 10,
        response_bytes: 20,
        response_content_type: 'application/json',
      }),
      '',
      '{"id": "cut',
      JSON.stringify({ id: 'b', started: '2026-12-13T10:01:00Z', status: 0, error: 'Read timeout' }),
      JSON.stringify({ started: 'x' }),
    ].join('\n');
    const { calls, unreadable } = parseExchanges(text);
    expect(calls.map((c) => c.id)).toEqual(['a', 'b']);
    expect(unreadable).toBe(2);
    expect(calls.map((c) => c.contentType)).toEqual(['application/json', '']);
    expect(calls[1]?.error).toBe('Read timeout');
    const [first, second] = calls;
    if (!first || !second) throw new Error('not parsed');
    expect(callDuration(first)).toBe('8.4 s');
    expect(callDuration(second)).toBe('Unknown');
  });

  it('reads the status as success, warning or danger', () => {
    const c = { status: 200 } as ModelExchange;
    expect(callStatus(c)).toEqual({ label: '200', tone: 'success' });
    expect(callStatus({ ...c, error: 'unexpected EOF' })).toEqual({
      label: '200, cut short',
      tone: 'danger',
    });
    expect(callStatus({ ...c, status: 529, error: 'unexpected EOF' }).label).toBe('529');
    expect(callStatus({ ...c, status: 0 }).label).toBe('No response');
    expect(callStatus({ ...c, status: 529 }).tone).toBe('danger');
    expect(callStatus({ ...c, status: 400 }).tone).toBe('warning');
  });
});
