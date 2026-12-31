import { atEnd } from '../../hooks/atEnd';
import { useLogTextSize } from '../../hooks/useLogTextSize';
import { useEffect, useId, useRef, useState } from 'react';
import { FollowIcon, WrapIcon } from '../../icons';
import { Button } from '../Button';
import './LogView.css';
import { count as plural } from '../../format/plural';
import { LogTextSize } from './LogTextSize';
import { recordParts, type LogLine } from './logRecord';

export type { LogLevel, LogLine } from './logRecord';

export interface LogViewProps {
  label: string;
  lines: readonly LogLine[];
  /** New lines are arriving: they are announced, and "Follow" brings back who scrolled up. */
  live?: boolean;
}

/** "Deploy log, 42 lines". */
function count(n: number): string {
  return plural(n, 'line');
}

/**
 * A log in the CLI's style: time, the level on five columns in its color, the component, the
 * message and the key=value attributes, quoted as the backend console quotes them. Lines wrap by
 * default; the wrap toggle keeps each on one line with horizontal scrolling. A log
 * follows its end as lines come. Scrolling up stops that, and a live log then shows "Follow"; scrolling
 * back to the end resumes it. The text is as large as the user chose for every log.
 */
export function LogView({ label, lines, live = false }: LogViewProps) {
  const labelId = useId();
  const box = useRef<HTMLDivElement>(null);
  const [wrap, setWrap] = useState(true);
  const [follow, setFollow] = useState(true);
  const { step, style } = useLogTextSize();

  useEffect(() => {
    const el = box.current;
    if (el && follow) el.scrollTop = el.scrollHeight;
  }, [lines, follow, step]);

  return (
    <div className="hs-log">
      <div className="hs-log__bar">
        <span className="hs-log__label" id={labelId}>
          {label}
          <span className="hs-log__count">{count(lines.length)}</span>
        </span>
        <LogTextSize />
        <Button
          label="Wrap lines"
          variant="ghost"
          size="sm"
          icon={WrapIcon}
          aria-pressed={wrap}
          onClick={() => {
            setWrap((w) => !w);
          }}
        />
        {live && !follow && (
          <Button
            label="Follow"
            variant="ghost"
            size="sm"
            icon={FollowIcon}
            onClick={() => {
              setFollow(true);
            }}
          />
        )}
      </div>
      <div
        ref={box}
        style={style}
        className={wrap ? 'hs-log__lines' : 'hs-log__lines hs-log__lines--nowrap'}
        role="log"
        aria-labelledby={labelId}
        aria-live={live ? 'polite' : 'off'}
        tabIndex={0}
        onScroll={(e) => {
          setFollow(atEnd(e.currentTarget));
        }}
      >
        {lines.map((l, i) => {
          const p = recordParts(l);
          return (
            <div key={i} className="hs-log__line">
              <span className="hs-log__time">{p.time}</span>{' '}
              <span className={`hs-log__level hs-log__level--${l.level}`}>{p.level}</span>{' '}
              {p.component && (
                <>
                  <span className="hs-log__component">{p.component}</span>{' '}
                </>
              )}
              <span className="hs-log__message">{p.message}</span>
              {p.attrs.map((a, n) => (
                <span key={n} className="hs-log__attr">
                  {a}
                </span>
              ))}
            </div>
          );
        })}
      </div>
    </div>
  );
}
