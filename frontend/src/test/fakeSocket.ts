/**
 * A WebSocket the test drives: it keeps what is sent and plays the server's side. Stub the global
 * WebSocket with it; `FakeSocket.last` is the last one opened.
 */
export class FakeSocket extends EventTarget {
  static last: FakeSocket | undefined;
  readonly sent: unknown[] = [];
  closed = false;
  binaryType = 'blob';
  constructor(readonly url: string) {
    super();
    FakeSocket.last = this;
  }
  /** Keeps a message. */
  send(data: unknown) {
    this.sent.push(data);
  }
  /** Marks the socket closed, as this side asked. */
  close() {
    this.closed = true;
  }
  /** Plays the server accepting the connection. */
  open() {
    this.dispatchEvent(new Event('open'));
  }
  /** Plays a message of the server: text, or bytes. */
  message(data: string | Uint8Array) {
    this.dispatchEvent(
      new MessageEvent('message', { data: typeof data === 'string' ? data : data.slice().buffer }),
    );
  }
  /** Plays the end of the connection, 1006 when it dropped. */
  end(code = 1006) {
    this.dispatchEvent(new CloseEvent('close', { code }));
  }
}

/** The last socket opened. */
export function lastSocket(): FakeSocket {
  if (!FakeSocket.last) throw new Error('no socket opened');
  return FakeSocket.last;
}
