import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ShellSessions, type ShellOptions } from './shellSessions';

const library = vi.hoisted(() => ({ fails: false }));

/** The terminal's surface the sessions use, on nothing. */
vi.mock('@xterm/xterm', () => ({
  get Terminal() {
    if (library.fails) throw new Error('Failed to fetch dynamically imported module');
    return class {
      options = {};
      rows = 24;
      cols = 80;
      loadAddon = vi.fn();
      open = vi.fn();
      attachCustomKeyEventHandler = vi.fn();
      write = vi.fn();
      dispose = vi.fn();
      onData = () => ({ dispose: vi.fn() });
    };
  },
}));
vi.mock('@xterm/addon-fit', () => ({
  FitAddon: class {
    fit = vi.fn();
  },
}));

const options = (o: Partial<ShellOptions> = {}): ShellOptions => ({
  node: 'plc-1',
  history: [],
  connect: vi.fn(() => ({ send: vi.fn(), resize: vi.fn(), close: vi.fn() })),
  input: true,
  closed: false,
  onClose: vi.fn(),
  ...o,
});

describe('ShellSessions', () => {
  beforeEach(() => {
    library.fails = false;
    vi.stubGlobal('matchMedia', vi.fn());
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe = vi.fn();
        disconnect = vi.fn();
      },
    );
    Object.defineProperty(document, 'fonts', { value: { ready: Promise.resolve() }, configurable: true });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    Reflect.deleteProperty(document, 'fonts');
  });

  it('says that the terminal did not load, and loads it again on Reconnect', async () => {
    const sessions = new ShellSessions();
    const opts = options();
    library.fails = true;
    sessions.attach('t1', document.body, opts);
    await vi.waitFor(() => {
      expect(opts.onClose).toHaveBeenCalledExactlyOnceWith(
        'The terminal did not load. If Reconnect does not help, reload the page.',
      );
    });
    expect(opts.connect).not.toHaveBeenCalled();

    library.fails = false;
    sessions.reconnect('t1', opts);
    await vi.waitFor(() => {
      expect(opts.connect).toHaveBeenCalledOnce();
    });
    expect(opts.onClose).toHaveBeenCalledOnce();
    sessions.dispose();
  });

  it('says nothing of a terminal whose tab closed while it loaded', async () => {
    const sessions = new ShellSessions();
    const opts = options();
    library.fails = true;
    sessions.attach('t1', document.body, opts);
    sessions.dispose();
    await new Promise((r) => setTimeout(r, 20));
    expect(opts.onClose).not.toHaveBeenCalled();
  });
});
