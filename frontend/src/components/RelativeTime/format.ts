import { count } from '../../format/plural';
const MINUTE = 60;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/** Start of the local day of `d`. */
function startOfDay(d: Date): number {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

/** A moment ahead in words: "In 12 min", "In 3 h", "Tomorrow", "In 4 days", then the date itself. */
function formatAhead(date: Date, now: Date): string {
  const s = Math.floor((date.getTime() - now.getTime()) / 1000);
  if (s < MINUTE) return 'Now';
  if (s < HOUR) return `In ${String(Math.floor(s / MINUTE))} min`;
  const days = Math.round((startOfDay(date) - startOfDay(now)) / (DAY * 1000));
  if (days === 0) return `In ${String(Math.floor(s / HOUR))} h`;
  if (days === 1) return 'Tomorrow';
  if (days < 7) return `In ${count(days, 'day')}`;
  return new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short' }).format(date);
}

/**
 * `date` relative to `now` in words: "Just now", "12 min ago", "3 h ago", "Yesterday",
 * "4 days ago", "2 weeks ago", then the date itself. A future moment reads "In the future", which
 * only a skewed clock produces, unless `ahead` says the moment is meant to come (an expiry).
 */
export function formatRelative(date: Date, now: Date, ahead = false): string {
  const s = Math.floor((now.getTime() - date.getTime()) / 1000);
  if (ahead && s < 0) return formatAhead(date, now);
  if (s < -MINUTE) return 'In the future';
  if (s < MINUTE) return 'Just now';
  if (s < HOUR) return `${String(Math.floor(s / MINUTE))} min ago`;
  const days = Math.round((startOfDay(now) - startOfDay(date)) / (DAY * 1000));
  if (days === 0) return `${String(Math.floor(s / HOUR))} h ago`;
  if (days === 1) return 'Yesterday';
  if (days < 7) return `${count(days, 'day')} ago`;
  if (days < 35) return `${count(Math.floor(days / 7), 'week')} ago`;
  const sameYear = date.getFullYear() === now.getFullYear();
  return new Intl.DateTimeFormat('en-GB', {
    day: 'numeric',
    month: 'short',
    ...(sameYear ? {} : { year: 'numeric' }),
  }).format(date);
}

/** The full local date and time: "13 Dec 2026, 19:54". */
export function formatFull(date: Date): string {
  return new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeStyle: 'short' }).format(date);
}
