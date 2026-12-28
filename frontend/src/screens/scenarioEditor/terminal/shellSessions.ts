import type { FitAddon } from '@xterm/addon-fit';
import type { ITheme, Terminal } from '@xterm/xterm';
import type { ShellConnection, ShellConnector } from './types';

/** What a shell tab asks of its session when it shows. */
export interface ShellOptions {
  node: string;
  /** Output before this view opened, written once when the terminal is made. */
  history: readonly string[];
  connect: ShellConnector | undefined;
  /** The node runs: the shell connects and takes input. */
  input: boolean;
  /** The connection is closed: the output is dimmed and nothing connects until Reconnect. */
  closed: boolean;
  onClose: (reason: string) => void;
}

/** One tab's terminal, kept across tab switches and moves between groups. */
interface Session {
  /** The terminal's own element, moved into whichever panel shows the tab. */
  box: HTMLDivElement;
  term?: Terminal;
  fit?: FitAddon;
  connection?: ShellConnection | undefined;
  opts: ShellOptions;
  /** The terminal is being loaded. */
  loading: boolean;
  /** The session is over: a terminal that loads later is dropped. */
  ended: boolean;
  /** Stops what follows the terminal's size, theme and input. */
  cleanups: (() => void)[];
}

/** The terminal palette, read from the tokens where the terminal sits, so it follows the theme. */
function themeOf(el: Element, dim: boolean): ITheme {
  const css = getComputedStyle(el);
  const v = (name: string) => css.getPropertyValue(name).trim();
  return {
    background: v('--terminal-bg'),
    foreground: dim ? v('--terminal-dim') : v('--terminal-fg'),
    cursor: dim ? v('--terminal-bg') : v('--terminal-fg'),
    selectionBackground: v('--accent-tint'),
    black: v('--terminal-bg'),
    red: v('--terminal-red'),
    green: v('--terminal-green'),
    yellow: v('--terminal-yellow'),
    blue: v('--terminal-blue'),
    magenta: v('--terminal-magenta'),
    cyan: v('--terminal-cyan'),
    white: v('--terminal-fg'),
    brightBlack: v('--terminal-dim'),
  };
}

/** The code font size in px, which xterm.js takes as a number; it follows the user's text size. */
function codeSizePx(el: Element): number {
  const rem = Number.parseFloat(getComputedStyle(el).getPropertyValue('--type-code-size'));
  const root = Number.parseFloat(getComputedStyle(document.documentElement).fontSize);
  return Number.isFinite(rem) && Number.isFinite(root) ? rem * root : 14;
}

/** Whether xterm.js can run here; jsdom has no matchMedia or canvas. */
function canRunXterm(): boolean {
  return typeof window.matchMedia === 'function';
}

/**
 * The shells of one terminal dock. A session outlives the panel that shows it, so switching tabs,
 * moving a tab to the other group or closing the dock keeps the output and the connection; it ends
 * when its tab closes or the dock goes away.
 */
export class ShellSessions {
  private readonly sessions = new Map<string, Session>();

  /** Shows a tab's terminal in `host`, making it on first use, and applies `opts`. */
  attach(id: string, host: HTMLElement, opts: ShellOptions): void {
    let s = this.sessions.get(id);
    if (!s) {
      s = this.create(id, opts);
      this.sessions.set(id, s);
    }
    s.opts = opts;
    host.append(s.box);
    this.apply(s);
  }

  /** Takes the terminal out of its panel; the session goes on. */
  detach(id: string): void {
    this.sessions.get(id)?.box.remove();
  }

  /** Opens a new connection in the same terminal, under the kept output, or loads one that failed to. */
  reconnect(id: string, opts: ShellOptions): void {
    const s = this.sessions.get(id);
    if (!s) return;
    s.opts = { ...opts, closed: false };
    s.term?.write('\r\n\x1b[2m-- reconnected --\x1b[0m\r\n');
    if (s.term) this.apply(s);
    else this.load(s);
  }

  /** The terminal's text, for Download. */
  text(id: string): string | undefined {
    const s = this.sessions.get(id);
    if (!s) return undefined;
    if (!s.term) return s.box.textContent;
    const buffer = s.term.buffer.active;
    const out: string[] = [];
    for (let i = 0; i < buffer.length; i += 1) out.push(buffer.getLine(i)?.translateToString(true) ?? '');
    while (out.length > 0 && out[out.length - 1] === '') out.pop();
    return out.join('\n') + '\n';
  }

  /** Ends the sessions whose tabs are gone. */
  prune(keep: ReadonlySet<string>): void {
    for (const [id, s] of this.sessions) {
      if (!keep.has(id)) {
        this.stop(s);
        this.sessions.delete(id);
      }
    }
  }

  /** Ends every session. */
  dispose(): void {
    this.prune(new Set());
  }

  private create(id: string, opts: ShellOptions): Session {
    const box = document.createElement('div');
    box.className = 'sc-term-shell__screen';
    box.dataset.tab = id;
    const s: Session = { box, opts, loading: false, ended: false, cleanups: [] };
    // A read-only stand-in where xterm.js cannot run (tests): the output so far.
    if (!canRunXterm()) box.textContent = opts.history.join('\n');
    else this.load(s);
    return s;
  }

  /** Ends a session: its connection and its terminal. */
  private stop(s: Session): void {
    s.ended = true;
    s.connection?.close();
    s.connection = undefined;
    for (const c of s.cleanups) c();
    s.term?.dispose();
    s.box.remove();
  }

  /** Loads a session's terminal; a failure closes the shell with its reason, and Reconnect tries again. */
  private load(s: Session): void {
    if (s.loading || !canRunXterm()) return;
    s.loading = true;
    this.open(s)
      .catch(() => {
        if (!s.ended)
          s.opts.onClose('The terminal did not load. If Reconnect does not help, reload the page.');
      })
      .finally(() => {
        s.loading = false;
      });
  }

  /** Makes the terminal in the session's box and connects it. */
  private async open(s: Session): Promise<void> {
    const { box } = s;
    // xterm.js is large: it loads with the first shell.
    const [x, f] = await Promise.all([import('@xterm/xterm'), import('@xterm/addon-fit')]);
    if (s.ended) return;
    const term = new x.Terminal({
      convertEol: true,
      fontFamily: getComputedStyle(box).getPropertyValue('--font-mono').trim() || 'monospace',
      fontSize: codeSizePx(box),
      // Below 1.4 the mono face's descenders are clipped.
      lineHeight: 1.4,
      scrollback: 5000,
      theme: themeOf(box, s.opts.closed),
    });
    const fit = new f.FitAddon();
    term.loadAddon(fit);
    term.open(box);
    // Tab completes in the shell; Shift+Tab leaves the terminal, so the keyboard is never trapped.
    term.attachCustomKeyEventHandler((e) => !(e.key === 'Tab' && e.shiftKey));
    if (s.opts.history.length > 0) term.write(s.opts.history.join('\r\n') + '\r\n');
    s.term = term;
    s.fit = fit;
    const data = term.onData((d) => s.connection?.send(d));
    const resize = () => {
      if (box.isConnected && box.clientWidth > 0) {
        fit.fit();
        s.connection?.resize(term.rows, term.cols);
      }
    };
    const ro = new ResizeObserver(resize);
    ro.observe(box);
    // A theme switch changes the tokens under the terminal.
    const mo = new MutationObserver(() => {
      term.options.theme = themeOf(box, s.opts.closed);
    });
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    void document.fonts.ready.then(resize);
    s.cleanups.push(
      () => {
        data.dispose();
      },
      () => {
        ro.disconnect();
      },
      () => {
        mo.disconnect();
      },
    );
    this.apply(s);
  }

  /** Brings a session in line with its options: theme, input, connection. */
  private apply(s: Session): void {
    const { term, opts } = s;
    if (!term) return;
    term.options.theme = themeOf(s.box, opts.closed);
    term.options.disableStdin = !opts.input || opts.closed;
    term.options.cursorBlink = opts.input && !opts.closed;
    if (opts.input && !opts.closed && !s.connection && opts.connect) {
      s.connection = opts.connect(opts.node, {
        onOutput: (d) => {
          term.write(d);
        },
        onClose: (reason) => {
          s.connection = undefined;
          s.opts.onClose(reason);
        },
      });
      s.fit?.fit();
      s.connection.resize(term.rows, term.cols);
    }
    if ((!opts.input || opts.closed) && s.connection) {
      const c = s.connection;
      s.connection = undefined;
      c.close();
    }
  }
}
