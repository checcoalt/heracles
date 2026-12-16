import { render, screen } from '@testing-library/react';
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

  it('announces new lines only when live', () => {
    const { rerender } = render(<LogView label="a" lines={LINES} />);
    expect(screen.getByRole('log').getAttribute('aria-live')).toBe('off');
    rerender(<LogView label="a" lines={LINES} live />);
    expect(screen.getByRole('log').getAttribute('aria-live')).toBe('polite');
  });
});
