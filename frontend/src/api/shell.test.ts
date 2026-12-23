import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  SHELL_DROPPED,
  SHELL_EXITED,
  SHELL_UNREACHABLE,
  inputFrames,
  readFrame,
  shellConnector,
  shellUrl,
} from './shell';

describe('shellUrl', () => {
  it('follows the page TLS and escapes the names', () => {
    expect(shellUrl('http://127.0.0.1:5174', 'swat s1', 'plc/1')).toBe(
      'ws://127.0.0.1:5174/ws/scenarios/swat%20s1/nodes/plc%2F1/shell',
    );
    expect(shellUrl('https://lab.example', 'a', 'b')).toBe('wss://lab.example/ws/scenarios/a/nodes/b/shell');
  });
});

describe('readFrame', () => {
  it('decodes output, error and closed frames', () => {
    expect(readFrame(JSON.stringify({ type: 'output', data: btoa('hi') }))).toEqual({
      type: 'output',
      data: new Uint8Array([104, 105]),
    });
    expect(readFrame('{"type":"error","detail":"no shell"}')).toEqual({ type: 'error', detail: 'no shell' });
    expect(readFrame('{"type":"error"}')).toEqual({ type: 'error', detail: '' });
    expect(readFrame('{"type":"closed"}')).toEqual({ type: 'closed' });
  });

  it('drops what it does not read', () => {
    expect(readFrame('not json')).toBeUndefined();
    expect(readFrame('null')).toBeUndefined();
    expect(readFrame('{"type":"output"}')).toBeUndefined();
    expect(readFrame('{"type":"other"}')).toBeUndefined();
  });
});

describe('inputFrames', () => {
  /** The bytes frames carry, joined. */
  const bytesOf = (frames: string[]) =>
    frames.flatMap((f) => {
      const { type, data } = JSON.parse(f) as { type: string; data: string };
      expect(type).toBe('input');
      return Array.from(atob(data), (c) => c.charCodeAt(0));
    });

  it('sends the keystrokes as UTF-8 in base64', () => {
    const frames = inputFrames('ls \u00e8');
    expect(frames).toHaveLength(1);
    expect(bytesOf(frames)).toEqual([...new TextEncoder().encode('ls \u00e8')]);
  });

  it('splits a long paste into frames the backend takes, without losing a byte', () => {
    const paste = '\u00e8'.repeat(50_000);
    const frames = inputFrames(paste);
    expect(Math.max(...frames.map((f) => f.length))).toBeLessThan(32 * 1024);
    expect(new TextDecoder().decode(Uint8Array.from(bytesOf(frames)))).toBe(paste);
  });
});

/** A WebSocket the test drives: it records what is sent and plays the server's side. */
class FakeSocket {
  static last: FakeSocket | undefined;
  readonly sent: string[] = [];
  closed = false;
  onopen: (() => void) | null = null;
  onmessage: ((e: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  constructor(readonly url: string) {
    FakeSocket.last = this;
  }
  /** Records a frame. */
  send(data: string) {
    this.sent.push(data);
  }
  /** Marks the socket closed, as the browser would. */
  close() {
    this.closed = true;
  }
  /** Plays a server frame. */
  frame(msg: object) {
    this.onmessage?.({ data: JSON.stringify(msg) });
  }
}

/** The last fake socket made. */
function socket(): FakeSocket {
  if (!FakeSocket.last) throw new Error('no socket opened');
  return FakeSocket.last;
}

describe('shellConnector', () => {
  beforeEach(() => {
    vi.stubGlobal('WebSocket', FakeSocket);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('queues input until the socket opens, then relays output and resize', () => {
    const onOutput = vi.fn();
    const onClose = vi.fn();
    const conn = shellConnector('swat')('plc-1', { onOutput, onClose });
    expect(socket().url).toMatch(/\/ws\/scenarios\/swat\/nodes\/plc-1\/shell$/);
    conn.send('a');
    expect(socket().sent).toEqual([]);
    socket().onopen?.();
    conn.resize(24, 80);
    expect(socket().sent).toEqual([
      ...inputFrames('a'),
      JSON.stringify({ type: 'resize', rows: 24, cols: 80 }),
    ]);
    socket().frame({ type: 'output', data: btoa('$ ') });
    expect(onOutput).toHaveBeenCalledWith('$ ');
    expect(onClose).not.toHaveBeenCalled();
  });

  it('keeps a character split across two frames whole', () => {
    const onOutput = vi.fn();
    shellConnector('s')('n', { onOutput, onClose: vi.fn() });
    socket().onopen?.();
    const [b1 = 0, b2 = 0] = new TextEncoder().encode('\u00e8');
    socket().frame({ type: 'output', data: btoa(String.fromCharCode(b1)) });
    socket().frame({ type: 'output', data: btoa(String.fromCharCode(b2)) });
    expect(onOutput.mock.calls.map((c) => c[0] as string).join('')).toBe('\u00e8');
  });

  it("reports the backend's error once, not the close that follows", () => {
    const onClose = vi.fn();
    shellConnector('s')('n', { onOutput: vi.fn(), onClose });
    socket().onopen?.();
    socket().frame({ type: 'error', detail: 'scenario not running' });
    socket().frame({ type: 'closed' });
    socket().onclose?.();
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledWith('scenario not running');
    expect(socket().closed).toBe(true);
  });

  it('tells an exited shell from a dropped connection and from one that never opened', () => {
    const exited = vi.fn();
    shellConnector('s')('n', { onOutput: vi.fn(), onClose: exited });
    socket().onopen?.();
    socket().frame({ type: 'closed' });
    expect(exited).toHaveBeenCalledWith(SHELL_EXITED);

    const dropped = vi.fn();
    shellConnector('s')('n', { onOutput: vi.fn(), onClose: dropped });
    socket().onopen?.();
    socket().onclose?.();
    expect(dropped).toHaveBeenCalledWith(SHELL_DROPPED);

    const never = vi.fn();
    shellConnector('s')('n', { onOutput: vi.fn(), onClose: never });
    socket().onclose?.();
    expect(never).toHaveBeenCalledWith(SHELL_UNREACHABLE);
  });

  it('reports nothing for a close this side asked for, and sends nothing after it', () => {
    const onClose = vi.fn();
    const onOutput = vi.fn();
    const conn = shellConnector('s')('n', { onOutput, onClose });
    socket().onopen?.();
    conn.close();
    conn.send('x');
    socket().frame({ type: 'output', data: btoa('late') });
    socket().onclose?.();
    expect(onClose).not.toHaveBeenCalled();
    expect(onOutput).not.toHaveBeenCalled();
    expect(socket().sent).toEqual([]);
  });
});
