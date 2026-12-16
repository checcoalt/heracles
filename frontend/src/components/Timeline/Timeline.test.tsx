import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { PlayIcon, StopIcon, WarningIcon } from '../../icons';
import { Timeline } from './Timeline';

const EVENTS = [
  { id: 'a', time: '10:14:55', dateTime: '2026-12-13T10:14:55Z', title: 'Run opened', icon: PlayIcon },
  {
    id: 'b',
    time: '12:58:03',
    title: 'Node exit',
    detail: 'attacker, exit code 1',
    icon: WarningIcon,
    tone: 'warning' as const,
  },
  { id: 'c', time: 'now', title: 'Recording', icon: StopIcon },
];

describe('Timeline', () => {
  it('lists the events in order, named by its label', () => {
    render(<Timeline label="Run timeline" events={EVENTS} />);
    const items = within(screen.getByRole('list', { name: 'Run timeline' })).getAllByRole('listitem');
    expect(items.map((i) => i.textContent)).toEqual([
      '10:14:55Run opened',
      '12:58:03Node exitattacker, exit code 1',
      'nowRecording',
    ]);
  });

  it('gives a moment a time element and leaves other times as text', () => {
    const { container } = render(<Timeline label="Run timeline" events={EVENTS} />);
    const times = container.querySelectorAll('time');
    expect(times).toHaveLength(1);
    expect(times[0]?.getAttribute('dateTime')).toBe('2026-12-13T10:14:55Z');
  });

  it('carries the tone as a class and hides the icon', () => {
    const { container } = render(<Timeline label="Run timeline" events={EVENTS} />);
    const warning = container.querySelector('.hs-timeline__event--warning');
    expect(warning?.textContent).toContain('Node exit');
    expect(warning?.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
  });

  it('renders an empty list without events', () => {
    render(<Timeline label="Run timeline" events={[]} />);
    expect(screen.getByRole('list', { name: 'Run timeline' }).children).toHaveLength(0);
  });
});
