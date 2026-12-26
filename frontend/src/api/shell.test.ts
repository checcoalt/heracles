import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeSocket, lastSocket } from '../test/fakeSocket';
import { SHELL_DROPPED, SHELL_ENDED, SHELL_UNREACHABLE, shellConnector } from './shell';

const bytes = (text: string) => new TextEncoder().encode(text);

/** A shell of plc-1 with its socket, still connecting. */
function shell() {
  const onOutput = vi.fn<(data: string) => void>();
  const onClose = vi.fn<(reason: string) => void>();
  const conn = shellConnector('swat')('plc-1', { onOutput, onClose });
  return { conn, onOutput, onClose, socket: lastSocket() };
}

describe('shellConnector', () => {
  beforeEach(() => {
    vi.stubGlobal('WebSocket', FakeSocket);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('queues input until the socket opens, then sends keys as bytes and the size as text', () => {
    const { conn, onOutput, onClose, socket } = shell();
    expect(socket.url).toMatch(/\/ws\/scenarios\/swat\/nodes\/plc-1\/shell$/);
    conn.send('l\u00e8');
    expect(socket.sent).toEqual([]);
    socket.open();
    conn.resize(24, 80);
    expect(socket.sent).toEqual([bytes('l\u00e8'), '{"rows":24,"cols":80}']);
    socket.message(bytes('$ '));
    expect(onOutput).toHaveBeenCalledWith('$ ');
    expect(onClose).not.toHaveBeenCalled();
  });

  it('splits a long paste into messages the backend takes, without losing a byte', () => {
    const { conn, socket } = shell();
    socket.open();
    const paste = '\u00e8'.repeat(50_000);
    conn.send(paste);
    const sent = socket.sent as Uint8Array[];
    expect(Math.max(...sent.map((m) => m.length))).toBeLessThan(32 * 1024);
    expect(new TextDecoder().decode(Uint8Array.from(sent.flatMap((m) => [...m])))).toBe(paste);
  });

  it('keeps a character split across two messages whole', () => {
    const { onOutput, socket } = shell();
    socket.open();
    const [b1 = 0, b2 = 0] = bytes('\u00e8');
    socket.message(Uint8Array.of(b1));
    socket.message(Uint8Array.of(b2));
    expect(onOutput.mock.calls.map((c) => c[0]).join('')).toBe('\u00e8');
  });

  it("reports the backend's error once, not the close that follows", () => {
    const { onClose, socket } = shell();
    socket.open();
    socket.message('the node is not running');
    socket.end(1008);
    expect(onClose.mock.calls).toEqual([['the node is not running']]);
    expect(socket.closed).toBe(true);
  });

  it('tells a session that ended from a dropped connection and from one that never opened', () => {
    const ended = shell();
    ended.socket.open();
    ended.socket.end(1000);
    expect(ended.onClose).toHaveBeenCalledWith(SHELL_ENDED);

    const dropped = shell();
    dropped.socket.open();
    dropped.socket.end();
    expect(dropped.onClose).toHaveBeenCalledWith(SHELL_DROPPED);

    const never = shell();
    never.socket.end();
    expect(never.onClose).toHaveBeenCalledWith(SHELL_UNREACHABLE);
  });

  it('reports nothing for a close this side asked for, and sends nothing after it', () => {
    const { conn, onOutput, onClose, socket } = shell();
    socket.open();
    conn.close();
    conn.send('x');
    socket.message(bytes('late'));
    socket.end();
    expect(onClose).not.toHaveBeenCalled();
    expect(onOutput).not.toHaveBeenCalled();
    expect(socket.sent).toEqual([]);
  });
});
