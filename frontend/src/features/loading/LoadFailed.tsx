import { useEffect, useRef, type ReactNode } from 'react';
import { Banner, Button, EmptyState } from '../../components';
import { clock } from '../../format/clock';
import { FailIcon, type IconComponent } from '../../icons';

export interface LoadFailedProps {
  /** What could not be read, as the title names it: "the tutorials", "the VM images". */
  what: string;
  /** Why, in the backend's or the error's own sentence. */
  reason: string;
  onRetry: () => void;
  /** Another way out, after Retry. */
  action?: ReactNode;
  /**
   * Something the backend itself could not reach, such as Docker: it is named in the title in
   * place of what the page reads, with its icon and what to do about it.
   */
  dependency?: { name: string; icon: IconComponent; remedy: string };
}

/**
 * A page's first read failed: the same message on every page, with the reason and Retry, which
 * takes focus so the keyboard starts on the way out.
 */
export function LoadFailed({ what, reason, onRetry, action, dependency }: LoadFailedProps) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current?.querySelector<HTMLElement>('button')?.focus();
  }, []);
  return (
    <div ref={ref}>
      <EmptyState
        icon={dependency?.icon ?? FailIcon}
        tone="danger"
        title={dependency ? `${dependency.name} is not reachable` : `Could not load ${what}`}
        actions={
          <>
            <Button label="Retry" variant="primary" onClick={onRetry} />
            {action}
          </>
        }
      >
        {dependency ? `${reason} ${dependency.remedy}` : reason}
      </EmptyState>
    </div>
  );
}

export interface LoadFailedNoticeProps {
  /** What could not be read, as the title names it: "the files", "version control". */
  what: string;
  reason: string;
  /** Unset when the panel's owner offers no second try. */
  onRetry?: (() => void) | undefined;
}

/** A panel or a part of a page whose read failed: the same message as a page's, as a banner. */
export function LoadFailedNotice({ what, reason, onRetry }: LoadFailedNoticeProps) {
  return (
    <Banner
      tone="danger"
      live
      title={`Could not load ${what}.`}
      actions={onRetry && <Button label="Retry" size="sm" onClick={onRetry} />}
    >
      {reason}
    </Banner>
  );
}

export interface StaleNoticeProps {
  /** What is still on screen, as the sentence names it: "the list", "the library". */
  what: string;
  /** When what is on screen was read. */
  asOf: Date;
  /** Why the refresh failed. */
  reason: string;
  onRetry: () => void;
  /** A retry is running. */
  refreshing?: boolean;
}

/** A later read failed: the page keeps what it had and says from when, the same way everywhere. */
export function StaleNotice({ what, asOf, reason, onRetry, refreshing = false }: StaleNoticeProps) {
  return (
    <Banner
      tone="warning"
      live
      title="Could not refresh."
      actions={<Button label="Retry" size="sm" busy={refreshing} onClick={onRetry} />}
    >
      {`Showing ${what} as of ${clock(asOf)}. ${reason}`}
    </Banner>
  );
}
