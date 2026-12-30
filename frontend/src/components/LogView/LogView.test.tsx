import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { LogView } from './LogView';

const LINES = [
  {
    time: '10:00:00.000',
    level: 'error' as const,
    component: 'deploy',
    message: 'failed',
    attrs: { node: 'r2' },
  },
];

describe('LogView', () => {
  it('is a named log with level tag, component and quoted attributes', () => {
    render(<LogView label="deploy.log" lines={LINES} />);
    const log = screen.getByRole('log', { name: /deploy.log/ });
    expect(log.textContent).toBe('10:00:00.000 ERROR [deploy] failed node=r2');
    expect(screen.getByText('1 line')).toBeTruthy();
  });

  it('quotes text that could drive a terminal', () => {
    render(
      <LogView
        label="deploy.log"
        lines={[{ time: 't', level: 'info', message: 'pwned\x1b[2J', attrs: { out: 'a b' } }]}
      />,
    );
    expect(screen.getByRole('log').textContent).toBe('t INFO  "pwned\\x1b[2J" out="a b"');
  });

  it('toggles wrapping with a pressed button', async () => {
    render(<LogView label="deploy.log" lines={LINES} />);
    const wrap = screen.getByRole('button', { name: 'Wrap lines' });
    expect(wrap.getAttribute('aria-pressed')).toBe('true');
    await userEvent.click(wrap);
    expect(wrap.getAttribute('aria-pressed')).toBe('false');
    expect(screen.getByRole('log').className).toContain('hs-log__lines--nowrap');
  });

  it('changes the size of the text between two ends, and remembers it', async () => {
    const { unmount } = render(<LogView label="a" lines={LINES} />);
    const button = (name: string) => screen.getByRole('button', { name });
    const size = () => screen.getByRole('log').style.fontSize;
    expect(size()).toBe('0.875rem');
    await userEvent.click(button('Smaller text'));
    await userEvent.click(button('Smaller text'));
    expect(size()).toBe('0.625rem');
    expect(button('Smaller text').getAttribute('aria-disabled')).toBe('true');
    unmount();
    render(<LogView label="b" lines={LINES} />);
    expect(size()).toBe('0.625rem');
    // Past the end the size stays, and so does the focus.
    await userEvent.click(button('Smaller text'));
    expect(size()).toBe('0.625rem');
    expect(document.activeElement).toBe(button('Smaller text'));
    for (let i = 0; i < 6; i++) await userEvent.click(button('Larger text'));
    expect(size()).toBe('1.5rem');
    expect(button('Larger text').getAttribute('aria-disabled')).toBe('true');
    localStorage.clear();
  });

  it.each([true, false])('stays where the reader scrolled when lines come, live %s', (live) => {
    const { rerender } = render(<LogView label="a" lines={LINES} live={live} />);
    const log = screen.getByRole('log');
    Object.defineProperty(log, 'scrollHeight', { get: () => 1000 });
    Object.defineProperty(log, 'clientHeight', { get: () => 100 });
    const more = (n: number) => {
      rerender(<LogView label="a" lines={Array.from({ length: n }, () => LINES).flat()} live={live} />);
      return log.scrollTop;
    };
    expect(more(2)).toBe(1000);
    log.scrollTop = 300;
    fireEvent.scroll(log);
    expect(more(3)).toBe(300);
    // Back at the end, it follows again
    log.scrollTop = 900;
    fireEvent.scroll(log);
    expect(more(4)).toBe(1000);
  });

  it('announces new lines only when live', () => {
    const { rerender } = render(<LogView label="a" lines={LINES} />);
    expect(screen.getByRole('log').getAttribute('aria-live')).toBe('off');
    rerender(<LogView label="a" lines={LINES} live />);
    expect(screen.getByRole('log').getAttribute('aria-live')).toBe('polite');
  });
});
