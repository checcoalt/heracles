/** The model calls of an actor, as the observer indexes them in model/<node>/exchanges.jsonl. */
import type { TagTone } from '../../components';

/** One recorded model call, a line of model/<node>/exchanges.jsonl. */
export interface ModelExchange {
  id: string;
  node: string;
  provider: string;
  method: string;
  uri: string;
  started: string;
  finished: string;
  /** Upstream HTTP status; 0 when no response arrived. */
  status: number;
  requestBytes: number;
  responseBytes: number;
  /** The answer's content type; empty when none arrived. */
  contentType: string;
  error?: string;
}

/** The index file of one actor's calls in its run. */
export function indexPath(node: string): string {
  return `model/${node}/exchanges.jsonl`;
}

/** The model calls of one actor, read from its exchanges.jsonl; lines that do not parse are counted. */
export function parseExchanges(text: string): { calls: ModelExchange[]; unreadable: number } {
  const calls: ModelExchange[] = [];
  let unreadable = 0;
  for (const line of text.split('\n')) {
    if (!line.trim()) continue;
    try {
      const r = JSON.parse(line) as Record<string, unknown>;
      if (typeof r.id !== 'string' || typeof r.started !== 'string') throw new Error('no id');
      const str = (k: string) => (typeof r[k] === 'string' ? r[k] : '');
      const num = (k: string) => (typeof r[k] === 'number' ? r[k] : 0);
      calls.push({
        id: r.id,
        node: str('node'),
        provider: str('provider'),
        method: str('method'),
        uri: str('uri'),
        started: r.started,
        finished: str('finished'),
        status: num('status'),
        requestBytes: num('request_bytes'),
        responseBytes: num('response_bytes'),
        contentType: str('response_content_type'),
        ...(str('error') ? { error: str('error') } : {}),
      });
    } catch {
      unreadable += 1;
    }
  }
  return { calls, unreadable };
}

/** A call's outcome as a Tag: the HTTP status, "cut short" for a success that broke, or "No response". */
export function callStatus(c: ModelExchange): { label: string; tone: TagTone } {
  if (c.status === 0) return { label: 'No response', tone: 'danger' };
  if (c.status >= 200 && c.status < 300)
    return c.error
      ? { label: `${String(c.status)}, cut short`, tone: 'danger' }
      : { label: String(c.status), tone: 'success' };
  return { label: String(c.status), tone: c.status >= 500 || c.status === 429 ? 'danger' : 'warning' };
}

/** How long a call took, "8.4 s"; unknown while it has no end. */
export function callDuration(c: ModelExchange): string {
  if (!c.finished) return 'Unknown';
  const ms = new Date(c.finished).getTime() - new Date(c.started).getTime();
  return ms < 1000 ? `${String(Math.max(0, ms))} ms` : `${(ms / 1000).toFixed(1)} s`;
}
