import { useId, type ReactNode } from 'react';
import {
  CheckIcon,
  CircleIcon,
  CurrentStepIcon,
  FailIcon,
  SpinnerIcon,
  type IconComponent,
} from '../../icons';
import './Progress.css';

export interface ProgressProps {
  label: string;
  /** Done so far, from 0 to 1; leave it out when the size of the work is unknown. */
  value?: number;
  /** The value in words, such as "23 of 36 nodes"; a percentage is the default. */
  valueText?: string;
  tone?: 'neutral' | 'success' | 'danger';
  /** An action on the right of the head, such as Cancel; its height is always reserved. */
  action?: ReactNode;
  /**
   * A small bar under its value, with the label kept for screen readers only: for a summary
   * where the context already names it, such as a section header.
   */
  compact?: boolean;
}

/** A bar for work with a known size, or a moving band for unknown size. */
export function Progress({
  label,
  value,
  valueText,
  tone = 'neutral',
  action,
  compact = false,
}: ProgressProps) {
  const labelId = useId();
  const known = value !== undefined;
  const pct = known ? Math.round(Math.min(1, Math.max(0, value)) * 100) : 0;
  const text = valueText ?? (known ? `${String(pct)}%` : undefined);
  const classes = [
    'hs-progress',
    !known && 'hs-progress--indeterminate',
    tone !== 'neutral' && `hs-progress--${tone}`,
    action !== undefined && 'hs-progress--with-action',
    compact && 'hs-progress--compact',
  ]
    .filter(Boolean)
    .join(' ');
  return (
    <div className={classes}>
      <div className="hs-progress__head">
        <span
          className={compact ? 'hs-progress__label hs-visually-hidden' : 'hs-progress__label'}
          id={labelId}
        >
          {label}
        </span>
        {text && <span className="hs-progress__value">{text}</span>}
        {action}
      </div>
      <div
        className="hs-progress__track"
        role="progressbar"
        aria-labelledby={labelId}
        {...(known && { 'aria-valuenow': pct, 'aria-valuemin': 0, 'aria-valuemax': 100 })}
        {...(valueText && { 'aria-valuetext': valueText })}
      >
        <div className="hs-progress__fill" style={known ? { width: `${String(pct)}%` } : undefined} />
      </div>
    </div>
  );
}

export type StepState = 'done' | 'current' | 'pending' | 'failed' | 'skipped';

export interface StepItem {
  id: string;
  /** The step's name; a node, so a path can make it a router link. */
  title: ReactNode;
  state: StepState;
  /** For the current step what it is doing; for a failed one the cause and what to do. */
  detail?: string;
  /** Elapsed time, such as "12 s". */
  time?: string;
  actions?: ReactNode;
}

const LOOK: Record<StepState, { icon: IconComponent; word: string }> = {
  done: { icon: CheckIcon, word: 'Done' },
  current: { icon: SpinnerIcon, word: 'In progress' },
  pending: { icon: CircleIcon, word: 'Not started' },
  failed: { icon: FailIcon, word: 'Failed' },
  skipped: { icon: CircleIcon, word: 'Skipped' },
};

export interface StepsProps {
  label: string;
  steps: readonly StepItem[];
  /**
   * activity: work the app is doing, the current step spins. path: a reader's way through
   * content, such as tutorial chapters; the current step is a ring with a dot, nothing moves,
   * every title reads in the primary color and the connector runs unbroken.
   */
  variant?: 'activity' | 'path';
}

/** A path's current step: a ring with a dot, still, since nothing is running. */
const CURRENT_ON_PATH = { icon: CurrentStepIcon, word: 'In progress' };

/** A long task as stages, each with its state, its time and, on failure, what to do. */
export function Steps({ label, steps, variant = 'activity' }: StepsProps) {
  const path = variant === 'path';
  return (
    <ol className={path ? 'hs-steps hs-steps--path' : 'hs-steps'} aria-label={label}>
      {steps.map((s) => {
        const { icon: Icon, word } = path && s.state === 'current' ? CURRENT_ON_PATH : LOOK[s.state];
        return (
          <li
            key={s.id}
            className={`hs-step is-${s.state}`}
            aria-current={s.state === 'current' ? 'step' : undefined}
          >
            <Icon className={s.state === 'current' && !path ? 'hs-icon hs-spinner' : 'hs-icon'} aria-hidden />
            <div className="hs-step__body">
              <span className="hs-step__title">
                <span className="hs-visually-hidden">{word}: </span>
                {s.title}
              </span>
              {s.detail && <p className="hs-step__detail">{s.detail}</p>}
              {s.actions && <div className="hs-step__actions">{s.actions}</div>}
            </div>
            <span className="hs-step__time">{s.time}</span>
          </li>
        );
      })}
    </ol>
  );
}
