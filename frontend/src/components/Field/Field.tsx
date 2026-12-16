import type { ReactNode } from 'react';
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
    <p className="hs-field__error" id={messageId(controlId)}>
      <AlertIcon className="hs-icon" aria-hidden />
      {error}
    </p>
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
