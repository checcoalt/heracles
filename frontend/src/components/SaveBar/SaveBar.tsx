import type { ReactNode } from 'react';
import { Button } from '../Button';
import './SaveBar.css';

export interface SaveBarProps {
  /** Unsaved changes; with none, no error and no save running, the bar is not shown. */
  count: number;
  /** What the changes are and where they go: "Saved to config.toml; backend values apply after a restart." */
  hint?: string;
  onSave: () => void;
  onDiscard: () => void;
  /** Opens the list of changes, when the page has one. */
  onReview?: () => void;
  /** A save is running: Save shows a spinner and the count says so. */
  busy?: boolean;
  /** Why the last save failed, as a danger Banner; the changes are kept. */
  error?: ReactNode;
  /** Words for the count; default "1 unsaved change", "3 unsaved changes". */
  countLabel?: (count: number) => string;
  /** Words while saving; default "Saving 3 changes". */
  busyLabel?: (count: number) => string;
}

/** "change" or "changes", by count. */
const noun = (n: number) => (n === 1 ? 'change' : 'changes');
const unsaved = (n: number) => `${String(n)} unsaved ${noun(n)}`;
const saving = (n: number) => `Saving ${String(n)} ${noun(n)}`;

/** A bar pinned to the bottom of the page while it holds unsaved changes, with Save and Discard. */
export function SaveBar({
  count,
  hint,
  onSave,
  onDiscard,
  onReview,
  busy = false,
  error,
  countLabel = unsaved,
  busyLabel = saving,
}: SaveBarProps) {
  if (count === 0 && !busy && !error) return null;
  return (
    <div className="hs-save-bar" role="region" aria-label="Unsaved changes">
      <div className="hs-save-bar__inner">
        {error}
        <div className="hs-save-bar__text">
          <span className="hs-save-bar__count" role="status">
            {busy ? busyLabel(count) : countLabel(count)}
          </span>
          {hint && <span className="hs-save-bar__hint">{hint}</span>}
        </div>
        <div className="hs-save-bar__actions">
          {onReview && <Button label="Review changes" variant="ghost" onClick={onReview} />}
          {!busy && <Button label="Discard" onClick={onDiscard} />}
          <Button label={busy ? 'Saving' : 'Save'} variant="primary" busy={busy} onClick={onSave} />
        </div>
      </div>
    </div>
  );
}
