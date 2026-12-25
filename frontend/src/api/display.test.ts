import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeSocket, lastSocket } from '../test/fakeSocket';
import { DISPLAY_ENDED, DISPLAY_UNREACHABLE, openDisplay } from './display';

/** noVNC's client as the display uses it: jsdom has no canvas for the real one. */
const rfb = vi.hoisted(() => ({ last: undefined as FakeRfb | undefined }));
interface FakeRfb extends EventTarget {
  socket: FakeSocket;
  received: unknown[];
  calls: string[];
  scaleViewport: boolean;
}

vi.mock('@novnc/novnc', () => ({
  default: class extends EventTarget implements FakeRfb {
    received: unknown[] = [];
    calls: string[] = [];
    scaleViewport = false;
    constructor(
      host: HTMLElement,
      readonly socket: FakeSocket,
    ) {
      super();
      const canvas = document.createElement('canvas');
      canvas.tabIndex = -1;
      host.append(canvas);
      // noVNC listens after the socket's opener did, and reports the end of the socket itself.
      socket.addEventListener('message', (e) => this.received.push((e as MessageEvent).data));
      socket.addEventListener('close', () => this.dispatchEvent(new CustomEvent('disconnect')));
      rfb.last = this;
    }
    focus() {
      this.calls.push('focus');
    }
    sendCtrlAltDel() {
      this.calls.push('ctrl-alt-del');
    }
    disconnect() {
      this.calls.push('disconnect');
      this.dispatchEvent(new CustomEvent('disconnect'));
    }
  },
}));

/** A display of hmi-1 opened in an element of the page, with noVNC's client. */
function display() {
  const host = document.createElement('div');
  document.body.append(host);
  const onConnect = vi.fn();
  const onEnd = vi.fn();
  const screen = openDisplay('swat', 'hmi-1', host, { onConnect, onEnd, hintId: 'hint' });
  const client = rfb.last;
  if (!client) throw new Error('noVNC was not started');
  return { host, onConnect, onEnd, screen, client, socket: lastSocket() };
}

describe('openDisplay', () => {
  beforeEach(() => {
    vi.stubGlobal('WebSocket', FakeSocket);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    document.body.replaceChildren();
  });

  it('runs noVNC on the display socket, scaled to the window, and reports the connection', () => {
    const d = display();
    expect(d.socket.url).toMatch(/\/ws\/scenarios\/swat\/nodes\/hmi-1\/display$/);
    expect(d.client.scaleViewport).toBe(true);
    d.socket.message(new Uint8Array([82, 70, 66]));
    expect(d.client.received).toHaveLength(1);
    d.client.dispatchEvent(new CustomEvent('connect'));
    expect(d.onConnect).toHaveBeenCalledOnce();
    expect(d.onEnd).not.toHaveBeenCalled();
  });

  it('names the screen and lets Tab reach it', () => {
    const canvas = display().host.querySelector('canvas');
    expect(canvas?.tabIndex).toBe(0);
    expect(canvas?.getAttribute('aria-label')).toBe('Screen of hmi-1');
    expect(canvas?.getAttribute('aria-describedby')).toBe('hint');
  });

  it("gives the backend's error as the reason, keeping it from noVNC, and tells a wait from a refusal", () => {
    const waiting = display();
    waiting.socket.message('the vm is not ready yet');
    waiting.socket.end(1013);
    expect(waiting.client.received).toEqual([]);
    expect(waiting.onEnd.mock.calls).toEqual([[{ reason: 'the vm is not ready yet', retry: true }]]);

    const refused = display();
    refused.socket.message('the vm has no graphical display');
    refused.socket.end(1008);
    expect(refused.onEnd.mock.calls).toEqual([[{ reason: 'the vm has no graphical display', retry: false }]]);
  });

  it('tells a display that ended from a backend that never answered', () => {
    const ended = display();
    ended.socket.open();
    ended.socket.end(1000);
    expect(ended.onEnd).toHaveBeenCalledWith({ reason: DISPLAY_ENDED, retry: false });
    const never = display();
    never.socket.end();
    expect(never.onEnd).toHaveBeenCalledWith({ reason: DISPLAY_UNREACHABLE, retry: false });
  });

  it('sends Ctrl+Alt+Del, takes the keyboard, and releases the keys the vm holds', () => {
    const d = display();
    const released = vi.fn();
    window.addEventListener('blur', released);
    d.screen.sendCtrlAltDel();
    d.screen.focus();
    d.screen.releaseKeys();
    window.removeEventListener('blur', released);
    expect(d.client.calls).toEqual(['ctrl-alt-del', 'focus']);
    expect(released).toHaveBeenCalledOnce();
  });

  it('closes once, and reports nothing for a close this side asked for', () => {
    const d = display();
    d.screen.close();
    expect(d.client.calls).toEqual(['disconnect']);
    expect(d.onEnd).not.toHaveBeenCalled();

    const over = display();
    over.socket.end();
    over.screen.close();
    expect(over.client.calls).toEqual([]);
  });
});
