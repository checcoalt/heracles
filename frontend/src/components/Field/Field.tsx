import type { ReactNode, Ref } from 'react';
import { AlertIcon } from '../../icons';
import './Field.css';

export interface FieldProps {
  /** The id of the control, so the label points at it. */
  controlId: string;
  label: string;
  /** Marks the field as optional; required is the default and needs no mark. */
  optional?: boolean;
  /** Help shown under the control; replaced by the error while there is one. */
  hint?: string | undefined;
  /** What is wrong and how to fix it, in plain words. */
  error?: string | undefined;
  /** The control box. */
  children: ReactNode;
  /** Shares the message line, at its end; a character count, for example. */
  aside?: ReactNode;
  /** Keeps the label for screen readers only, in a toolbar whose placeholder and value say it. */
  hideLabel?: boolean;
}

/** The id of the line under a control, for its aria-describedby. */
export function messageId(controlId: string): string {
  return `${controlId}-message`;
}

export interface FieldErrorProps {
  id?: string;
  /** Read out as soon as it appears, for a problem no control describes. */
  live?: boolean;
  children: ReactNode;
}

/** The line that says what is wrong with a field or a group of them. */
export function FieldError({ id, live = false, children }: FieldErrorProps) {
  return (
    <p className="hs-field__error" id={id} role={live ? 'alert' : undefined}>
      <AlertIcon className="hs-icon" aria-hidden />
      {children}
    </p>
  );
}

export interface ControlBoxProps {
  /** Code font, for identifiers, addresses and values. */
  mono?: boolean | undefined;
  /** sm: the 32 px control of a toolbar or a dense row. */
  size?: 'md' | 'sm';
  multiline?: boolean;
  invalid?: boolean;
  disabled?: boolean;
  readOnly?: boolean | undefined;
  className?: string | undefined;
  ref?: Ref<HTMLDivElement>;
  /** The native control, and what stands beside it. */
  children: ReactNode;
}

/** The bordered box around a native control, which shows its state. */
export function ControlBox({
  mono = false,
  size = 'md',
  multiline = false,
  invalid = false,
  disabled = false,
  readOnly = false,
  className,
  ref,
  children,
}: ControlBoxProps) {
  const classes = [
    'hs-control',
    multiline && 'hs-control--multiline',
    mono && 'hs-control--mono',
    size === 'sm' && 'hs-control--sm',
    invalid && 'is-invalid',
    disabled && 'is-disabled',
    readOnly && 'is-readonly',
    className,
  ]
    .filter(Boolean)
    .join(' ');
  return (
    <div className={classes} ref={ref}>
      {children}
    </div>
  );
}

/** Label, control and message line, shared by TextField, Select and the other form controls. */
export function Field({
  controlId,
  label,
  optional = false,
  hint,
  error,
  children,
  aside,
  hideLabel = false,
}: FieldProps) {
  const message = error ? (
    <FieldError id={messageId(controlId)}>{error}</FieldError>
  ) : (
    hint && (
      <p className="hs-field__hint" id={messageId(controlId)}>
        {hint}
      </p>
    )
  );
  return (
    <div className="hs-field">
      <label
        className={hideLabel ? 'hs-field__label hs-visually-hidden' : 'hs-field__label'}
        htmlFor={controlId}
      >
        {label}
        {optional && <span className="hs-field__optional"> (optional)</span>}
      </label>
      {children}
      {aside ? (
        <div className="hs-field__foot">
          {message}
          {aside}
        </div>
      ) : (
        message
      )}
    </div>
  );
}
