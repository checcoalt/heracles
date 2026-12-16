import { useEffect, useState } from 'react';
import { formatFull, formatRelative } from './format';

export interface RelativeTimeProps {
  /** The moment, as a Date or an ISO 8601 string. */
  value: Date | string;
  /** What happened at that moment, put before it: "Updated" gives "Updated 12 min ago". */
  label?: string;
  /** The moment is meant to come, such as an expiry: "In 3 h" instead of "In the future". */
  ahead?: boolean;
}

/** "Updated" and "Yesterday" give "Updated yesterday"; a date keeps its case: "Updated 3 Dec". */
export function withLabel(label: string | undefined, text: string): string {
  if (!label) return text;
  return `${label} ${text.charAt(0).toLowerCase()}${text.slice(1)}`;
}

const MINUTE_MS = 60_000;

/**
 * A moment as words relative to now ("12 min ago"), inside a time element with the full date as
 * its machine value and tooltip. It refreshes every minute.
 */
export function RelativeTime({ value, label, ahead = false }: RelativeTimeProps) {
  const date = typeof value === 'string' ? new Date(value) : value;
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const t = window.setInterval(() => {
      setNow(new Date());
    }, MINUTE_MS);
    return () => {
      window.clearInterval(t);
    };
  }, []);
  if (Number.isNaN(date.getTime())) return <span className="hs-time">Unknown time</span>;
  const full = formatFull(date);
  return (
    <time className="hs-time" dateTime={date.toISOString()} data-tip={withLabel(label, full)}>
      {withLabel(label, formatRelative(date, now, ahead))}
    </time>
  );
}
