import type { ReactNode } from 'react';
import type { IconComponent } from '../../icons';
import './Timeline.css';

export type TimelineTone = 'neutral' | 'accent' | 'success' | 'warning' | 'danger';

export interface TimelineEvent {
  id: string;
  /** The moment as shown: "10:14:55", "13 Dec, 10:14". */
  time: string;
  /** The moment as ISO 8601, for the time element; leave it out when the time is not a moment ("now"). */
  dateTime?: string;
  title: string;
  /** What happened, in a sentence; identifiers may use the code font. */
  detail?: ReactNode;
  /** The kind of event; the title says it too, so the icon is never the only cue. */
  icon: IconComponent;
  /** Colors the icon: accent for a milestone, warning or danger for a problem. */
  tone?: TimelineTone;
}

export interface TimelineProps {
  /** Names the list for screen readers: "Run timeline". */
  label: string;
  /** The events in the order they happened. */
  events: readonly TimelineEvent[];
}

/**
 * Time-stamped events in order, one per row: the time, an icon for the kind, a title and a line
 * of detail, joined by a rail. In a narrow container the time moves above the title.
 */
export function Timeline({ label, events }: TimelineProps) {
  return (
    <ol className="hs-timeline" aria-label={label}>
      {events.map(({ id, time, dateTime, title, detail, icon: Icon, tone = 'neutral' }) => (
        <li key={id} className={`hs-timeline__event hs-timeline__event--${tone}`}>
          {dateTime ? (
            <time className="hs-timeline__time" dateTime={dateTime}>
              {time}
            </time>
          ) : (
            <span className="hs-timeline__time">{time}</span>
          )}
          <span className="hs-timeline__mark">
            <Icon className="hs-icon" aria-hidden />
          </span>
          <div className="hs-timeline__body">
            <span className="hs-timeline__title">{title}</span>
            {detail !== undefined && <span className="hs-timeline__detail">{detail}</span>}
          </div>
        </li>
      ))}
    </ol>
  );
}
