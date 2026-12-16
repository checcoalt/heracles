import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { formatRelative } from './format';
import { RelativeTime, withLabel } from './RelativeTime';

const NOW = new Date(2026, 11, 13, 20, 0);
const before = (min: number) => new Date(NOW.getTime() - min * 60_000);

describe('formatRelative', () => {
  it.each([
    [0, 'Just now'],
    [12, '12 min ago'],
    [180, '3 h ago'],
    [21 * 60, 'Yesterday'],
    [4 * 1440, '4 days ago'],
    [8 * 1440, '1 week ago'],
    [20 * 1440, '2 weeks ago'],
  ])('%i minutes before reads %s', (min, text) => {
    expect(formatRelative(before(min), NOW)).toBe(text);
  });

  it('calls a moment of the previous evening Yesterday, even under 24 hours', () => {
    expect(formatRelative(new Date(2026, 11, 12, 23, 0), new Date(2026, 11, 13, 1, 0))).toBe('Yesterday');
  });

  it('writes the date after five weeks, with the year only when it differs', () => {
    expect(formatRelative(new Date(2026, 9, 1), NOW)).toBe('1 Oct');
    expect(formatRelative(new Date(2025, 9, 1), NOW)).toBe('1 Oct 2025');
  });

  it('never writes a negative age for a skewed clock', () => {
    expect(formatRelative(new Date(NOW.getTime() + 30_000), NOW)).toBe('Just now');
    expect(formatRelative(new Date(NOW.getTime() + 3_600_000), NOW)).toBe('In the future');
    // An expiry is meant to come.
    expect(formatRelative(new Date(NOW.getTime() + 12 * 60_000), NOW, true)).toBe('In 12 min');
    expect(formatRelative(new Date(NOW.getTime() - 60_000), NOW, true)).toBe('1 min ago');
  });
});

describe('RelativeTime', () => {
  it('puts the machine value in a time element', () => {
    const value = new Date(Date.now() - 5 * 60_000);
    render(<RelativeTime value={value} />);
    expect(screen.getByText('5 min ago').getAttribute('datetime')).toBe(value.toISOString());
  });

  it('says so when the value is not a date', () => {
    render(<RelativeTime value="nope" />);
    expect(screen.getByText('Unknown time')).toBeTruthy();
  });

  it('puts a label before the moment', () => {
    expect(withLabel('Updated', 'Yesterday')).toBe('Updated yesterday');
    expect(withLabel('Updated', '12 min ago')).toBe('Updated 12 min ago');
    expect(withLabel(undefined, 'Just now')).toBe('Just now');
  });
});
